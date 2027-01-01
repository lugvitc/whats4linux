package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"

	"github.com/getlantern/systray"
	"github.com/lugvitc/whats4linux/shared/socket"
)

var conn net.Conn
var mu sync.Mutex

// notifStateCh carries notification-switch states pushed by the main app so
// the checkbox can be updated once the menu is ready. Buffered so states
// received before the menu exists aren't lost.
var notifStateCh = make(chan bool, 8)

// windowVisibleCh carries the main window's state pushed by the app. The
// window also changes without the tray (its close button, a second start), so
// the menu follows these reports and never its own clicks.
var windowVisibleCh = make(chan bool, 8)

func connectSocket() error {
	c, err := net.Dial("unix", socket.HelperPath())
	if err != nil {
		return err
	}
	mu.Lock()
	conn = c
	mu.Unlock()
	return nil
}

func readCommands() error {
	for {
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			switch msg := scanner.Text(); msg {
			case "shutdown":
				fmt.Println("Received shutdown command from Whats4Linux, exiting systray.")
				systray.Quit()
				os.Exit(0)
			case "":
				// ignore empty keep-alive lines
			default:
				if !handleState(msg) {
					fmt.Println("Unknown command from Whats4Linux:", msg)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Println("Error reading from Whats4Linux socket:", err)
			systray.Quit()
			os.Exit(0)
		}
		// EOF: the app closed the connection, try to reconnect.
		if err := connectSocket(); err != nil {
			return err
		}
		askStates()
	}
}

// askStates asks the app for the states the menu shows, so it is right from
// the start and after reconnecting.
func askStates() {
	sendCommand("get_notifications_state")
	sendCommand(socket.CmdGetWindowState)
}

// handleState queues a state pushed by the app for the menu; it reports
// whether msg was one.
func handleState(msg string) bool {
	if visible, ok := socket.ParseWindowState(msg); ok {
		pushLatest(windowVisibleCh, visible)
		return true
	}
	switch msg {
	case "notifications_state:on":
		pushLatest(notifStateCh, true)
	case "notifications_state:off":
		pushLatest(notifStateCh, false)
	default:
		return false
	}
	return true
}

// pushLatest queues a state for the menu without ever blocking the socket
// read loop: if the buffer is full (menu not ready yet), the oldest state is
// dropped so the latest always wins.
func pushLatest(ch chan bool, state bool) {
	for {
		select {
		case ch <- state:
			return
		default:
			select {
			case <-ch:
			default:
			}
		}
	}
}

func sendCommand(cmd string) {
	mu.Lock()
	defer mu.Unlock()
	_, err := conn.Write([]byte(cmd + "\n"))
	if err != nil {
		fmt.Println("Error sending command to Whats4Linux:", err)
		systray.Quit()
		os.Exit(0)
	}
}

func isGermanLocale() bool {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.ToLower(strings.TrimSpace(os.Getenv(key))); v != "" {
			return strings.HasPrefix(v, "de")
		}
	}
	return false
}

func tr(en, de string) string {
	if isGermanLocale() {
		return de
	}
	return en
}

func main() {
	go func() {
		if err := connectSocket(); err != nil {
			fmt.Println("Whats4Linux not running, exiting systray.")
			os.Exit(0)
			return
		}
		askStates()
		if err := readCommands(); err != nil {
			fmt.Println("Error reading commands from Whats4Linux:", err)
			os.Exit(0)
			return
		}
	}()
	setName("Whats4Linux")
	systray.Run(func() {
		systray.SetTemplateIcon(icon, icon)
		systray.SetTooltip("Whats4Linux") // not drawn on Linux: setName
		mQuitOrig := systray.AddMenuItem(tr("Quit", "Beenden"), tr("Quit the whole app", "Anwendung vollständig beenden"))
		go func() {
			<-mQuitOrig.ClickedCh
			fmt.Println("Requesting quit")
			sendCommand("quit")
			systray.Quit()
			fmt.Println("Finished quitting")
		}()
		var mShow, mHide *systray.MenuItem
		mShow = systray.AddMenuItem(tr("Open", "Öffnen"), tr("Open Whats4Linux window", "Whats4Linux-Fenster öffnen"))
		mShow.Hide()
		mHide = systray.AddMenuItem(tr("Hide", "Ausblenden"), tr("Hide Whats4Linux window", "Whats4Linux-Fenster ausblenden"))
		go func() {
			for {
				<-mHide.ClickedCh
				sendCommand("hide")
			}
		}()
		go func() {
			for {
				<-mShow.ClickedCh
				sendCommand("show")
			}
		}()
		go func() {
			for visible := range windowVisibleCh {
				if visible {
					mHide.Show()
					mShow.Hide()
				} else {
					mShow.Show()
					mHide.Hide()
				}
			}
		}()
		// Checkbox mirroring the app's global notification switch. The app is
		// authoritative: clicking sends a toggle and the app replies with the
		// new state, which checks/unchecks the item.
		mNotifs := systray.AddMenuItemCheckbox(tr("Notifications", "Benachrichtigungen"), tr("Enable or disable desktop notifications", "Desktop-Benachrichtigungen aktivieren oder deaktivieren"), true)
		go func() {
			for {
				<-mNotifs.ClickedCh
				sendCommand("toggle_notifications")
			}
		}()
		go func() {
			for enabled := range notifStateCh {
				if enabled {
					mNotifs.Check()
				} else {
					mNotifs.Uncheck()
				}
			}
		}()
	}, func() {})
}
