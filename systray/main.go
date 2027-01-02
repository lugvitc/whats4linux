package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/getlantern/systray"
	"github.com/lugvitc/whats4linux/packaging"
	"github.com/lugvitc/whats4linux/shared/socket"
	"github.com/lugvitc/whats4linux/shared/trayicon"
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

// iconCh carries the look of the icon (trayicon.Styles) the app pushes.
var iconCh = make(chan string, 8)

func connectSocket() error {
	c, err := net.Dial("unix", socket.HelperPath())
	if err != nil {
		return err
	}
	mu.Lock()
	old := conn
	conn = c
	mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func readCommands() error {
	const (
		minBackoff = 100 * time.Millisecond
		maxBackoff = 2 * time.Second
		maxRetries = 10
	)
	backoff := minBackoff
	retries := 0
	for {
		mu.Lock()
		c := conn
		mu.Unlock()
		if c == nil {
			if err := connectSocket(); err != nil {
				return err
			}
			continue
		}
		scanner := bufio.NewScanner(c)
		readAny := false
		for scanner.Scan() {
			readAny = true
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
		if readAny {
			backoff = minBackoff
			retries = 0
		} else {
			retries++
			if retries > maxRetries {
				return fmt.Errorf("socket EOF loop after %d retries", maxRetries)
			}
			time.Sleep(backoff)
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
		// EOF: the app closed the connection, try to reconnect.
		if err := connectSocket(); err != nil {
			return err
		}
		askStates()
	}
}

// askStates asks the app for the states the tray shows, so it is right from
// the start and after reconnecting.
func askStates() {
	sendCommand("get_notifications_state")
	sendCommand(socket.CmdGetWindowState)
	sendCommand(socket.CmdGetTrayIcon)
}

// handleState queues a state pushed by the app for the tray; it reports
// whether msg was one.
func handleState(msg string) bool {
	if visible, ok := socket.ParseWindowState(msg); ok {
		pushLatest(windowVisibleCh, visible)
		return true
	}
	if style, ok := socket.ParseTrayIcon(msg); ok {
		pushLatest(iconCh, style)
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

// pushLatest queues a state for the tray without ever blocking the socket
// read loop: if the buffer is full (menu not ready yet), the oldest state is
// dropped so the latest always wins.
func pushLatest[T any](ch chan T, state T) {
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
	c := conn
	if c == nil {
		mu.Unlock()
		fmt.Println("Systray socket not connected yet, ignoring command:", cmd)
		return
	}
	_, err := c.Write([]byte(cmd + "\n"))
	mu.Unlock()
	if err != nil {
		fmt.Println("Error sending command to Whats4Linux:", err)
		systray.Quit()
		os.Exit(0)
	}
}

// trayIcon is the picture of a look the app asked for.
func trayIcon(style string) []byte {
	if img := trayicon.Image(style); img != nil {
		return img
	}
	return packaging.Icon
}

func main() {
	menu, err := socket.HelperMenuTexts(os.Getenv)
	if err != nil {
		fmt.Println("The tray is started by Whats4Linux:", err)
		os.Exit(1)
	}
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
		go func() {
			for style := range iconCh {
				systray.SetIcon(trayIcon(style))
			}
		}()
		systray.SetTooltip("Whats4Linux") // not drawn on Linux: setName
		mQuitOrig := systray.AddMenuItem(menu.Quit, "")
		go func() {
			<-mQuitOrig.ClickedCh
			fmt.Println("Requesting quit")
			sendCommand("quit")
			systray.Quit()
			fmt.Println("Finished quitting")
		}()
		var mShow, mHide *systray.MenuItem
		mShow = systray.AddMenuItem(menu.Open, "")
		mShow.Hide()
		mHide = systray.AddMenuItem(menu.Hide, "")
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
		mNotifs := systray.AddMenuItemCheckbox(menu.Notifications, "", true)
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
