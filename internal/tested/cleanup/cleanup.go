// Package cleanup removes temporary test files on normal exit and on SIGINT/SIGTERM.
package cleanup

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

var (
	mu    sync.Mutex
	paths = map[string]struct{}{}
	once  sync.Once
)

// Register remembers a path that must be removed on exit.
func Register(p string) {
	mu.Lock()
	paths[p] = struct{}{}
	mu.Unlock()
}

// Remove deletes a single registered path now.
func Remove(p string) {
	os.Remove(p)
	mu.Lock()
	delete(paths, p)
	mu.Unlock()
}

// All deletes every registered path.
func All() {
	mu.Lock()
	defer mu.Unlock()
	for p := range paths {
		os.Remove(p)
		delete(paths, p)
	}
}

// Pending returns the number of registered paths (for tests).
func Pending() int {
	mu.Lock()
	defer mu.Unlock()
	return len(paths)
}

// HandleSignals installs a SIGINT/SIGTERM/SIGHUP handler that cleans up and exits.
// onSignal (may be nil) runs first, e.g. to restore the terminal.
func HandleSignals(onSignal func()) {
	once.Do(func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		go func() {
			s := <-ch
			if onSignal != nil {
				onSignal()
			}
			All()
			code := 130
			if s == syscall.SIGTERM {
				code = 143
			}
			os.Exit(code)
		}()
	})
}
