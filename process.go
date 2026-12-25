package gusset

// Process is the running application. A component asks for it in its constructor.
type Process struct{ stop func() }

// Stop asks for a graceful stop, as SIGTERM does, and returns at once. Main returns when everything is closed. A second call
// does nothing.
func (p *Process) Stop() { p.stop() }
