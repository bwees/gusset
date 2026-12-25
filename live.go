package gusset

import "github.com/bwees/gusset/internal/rooms"

// LiveRooms counts the connections for live events in this process, and not in the other processes. A component asks for it
// in its constructor.
type LiveRooms struct{ rooms *rooms.Rooms }

// Connections is the number of connections in the room now. A user with two open tabs has two.
func (l *LiveRooms) Connections(room string) int { return l.rooms.Connections(room) }

// Occupied has the number of connections of each room that is not empty. web.Everyone is not in it.
func (l *LiveRooms) Occupied() map[string]int {
	out := map[string]int{}
	for _, s := range l.rooms.Sources {
		for room, count := range s.Occupied() {
			out[room] += count
		}
	}
	return out
}
