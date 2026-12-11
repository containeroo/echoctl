package execution

import "os"

// forwardSignals relays termination to the direct child until the returned function joins the relay.
func forwardSignals(process *os.Process, signals <-chan os.Signal) func() {
	done := make(chan struct{})
	joined := make(chan struct{})

	go func() {
		defer close(joined)
		for {
			select {
			case s, ok := <-signals:
				if !ok {
					return
				}
				// The process may already have exited when the signal is delivered.
				_ = process.Signal(s)
			case <-done:
				return
			}
		}
	}()

	return func() {
		close(done)
		<-joined
	}
}
