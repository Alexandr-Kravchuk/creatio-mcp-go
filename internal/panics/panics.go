// Package panics keeps a bug in one tool from ending the server. A panic that no code recovers ends the whole
// process, whichever goroutine it is on, and a recover sees only the panics of its own goroutine. So every
// goroutine of this server starts through Go (panics_test.go checks that), and a goroutine that somebody waits
// for hands its panic to the waiter as a *Recovered.
//
// What Go calls a fatal error (concurrent map writes, a stack over its limit, no memory left) is no panic and
// still ends the process.
package panics

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
)

// Log gets the stack of every recovered panic; a variable so that tests can read it. It is never stdout, which
// carries the MCP messages.
var Log io.Writer = os.Stderr

// Recovered is a panic that was stopped. As an error it says what went wrong, redacted and without the stack.
type Recovered struct{ text string }

func (r *Recovered) Error() string { return "internal error: " + r.text }

// Try runs work and returns the panic that ended it, or nil. The panic is logged here, once: one that Repanic
// raised again is passed on as it is.
func Try(work func()) (recovered *Recovered) {
	defer func() {
		value := recover()
		if value == nil {
			return
		}
		if raised, ok := value.(*Recovered); ok {
			recovered = raised
			return
		}
		recovered = &Recovered{text: redact.Text(fmt.Sprint(value))}
		fmt.Fprintf(Log, "creatio-mcp-go: %s\n%s", recovered.Error(), debug.Stack())
	}()
	work()
	return nil
}

// Repanic raises the panic of another goroutine on this one, so that the call that started it ends as if the
// work had run here. Nothing happens on nil.
func (r *Recovered) Repanic() {
	if r != nil {
		panic(r)
	}
}

// Go runs work on a goroutine of its own. A panic in it is logged and ends only that goroutine, after its
// deferred calls: whoever waits for the work must be released by one of them.
func Go(work func()) {
	go func() { Try(work) }()
}
