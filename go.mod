module github.com/lugvitc/whats4linux

go 1.26.5

require (
	git.sr.ht/~jackmordaunt/go-toast v1.1.2
	github.com/diamondburned/gotk4/pkg v0.4.1
	github.com/gen2brain/malgo v0.11.28
	github.com/go-ole/go-ole v1.3.0
	github.com/godbus/dbus/v5 v5.2.4
	github.com/joho/godotenv v1.5.1
	github.com/mattn/go-sqlite3 v1.14.53
	github.com/nyaruka/phonenumbers v1.8.1
	github.com/purpshell/meowcaller v0.0.0
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	github.com/urfave/cli v1.22.17
	go.mau.fi/util v0.11.1
	go.mau.fi/whatsmeow v0.0.0-20261127144454-3fe87b230cba
	golang.org/x/image v0.48.0
	golang.org/x/net v0.63.0
	golang.org/x/sys v0.50.0
	golang.org/x/text v0.44.0
	google.golang.org/protobuf v1.36.12
)

require (
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/beeper/argo-go v1.1.2 // indirect
	github.com/coder/websocket v1.8.15 // indirect
	github.com/cpuguy83/go-md2man/v2 v2.0.7 // indirect
	github.com/dlclark/regexp2/v2 v2.19.0 // indirect
	github.com/dop251/goja v0.0.0-20261229123615-bc4beeab621b // indirect
	github.com/elliotchance/orderedmap/v3 v3.2.0 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hajimehoshi/go-mp3 v0.3.4 // indirect
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/petermattis/goid v0.0.0-20261125140513-578663ba5663 // indirect
	github.com/pion/datachannel v1.6.4 // indirect
	github.com/pion/dtls/v3 v3.1.16 // indirect
	github.com/pion/logging v0.2.4 // indirect
	github.com/pion/opus v0.1.0 // indirect
	github.com/pion/randutil v0.1.0 // indirect
	github.com/pion/sctp v1.12.2 // indirect
	github.com/pion/transport/v5 v5.1.6 // indirect
	github.com/rs/zerolog v1.35.1 // indirect
	github.com/russross/blackfriday/v2 v2.1.0 // indirect
	github.com/vektah/gqlparser/v2 v2.5.64 // indirect
	go.mau.fi/libsignal v0.2.3 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/exp v0.0.0-20261124000051-d6646c509b6d // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)

// Our fork of meowcaller: upstream builds on hypermeow, a fork of whatsmeow, and
// we pass it our own client, so it has to build on stock whatsmeow.
replace github.com/purpshell/meowcaller v0.0.0 => github.com/whats4linux/meowcaller v0.1.5
