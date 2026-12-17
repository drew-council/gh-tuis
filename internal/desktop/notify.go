package desktop

import (
	"sync"

	"github.com/gen2brain/beeep"
)

// Notifier shows desktop notifications through the operating system:
// D-Bus, else notify-send, on Linux,
// and Notification Center, else osascript, on macOS.
type Notifier struct{}

var setApp sync.Once

// NewNotifier returns a Notifier whose notifications come from app.
// The first app named wins: beeep keeps one name for the process.
func NewNotifier(app string) Notifier {
	setApp.Do(func() { beeep.AppName = app })
	return Notifier{}
}

// Notify shows a notification. It may block for a second or two.
func (Notifier) Notify(title, body string) error {
	return beeep.Notify(title, body, "")
}
