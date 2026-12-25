// Package rooms connects the endpoints for live events to the components that count their connections.
package rooms

// Source is one endpoint.
type Source interface {
	Connections(room string) int
	Occupied() map[string]int
}

// Rooms has the endpoints of one application.
type Rooms struct{ Sources []Source }

func (r *Rooms) Connections(room string) (sum int) {
	for _, s := range r.Sources {
		sum += s.Connections(room)
	}
	return sum
}
