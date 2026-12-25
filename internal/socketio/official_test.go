package socketio_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/bwees/gusset/internal/socketio"
)

// envClient is a folder with socket.io-client in node_modules.
const envClient = "GUSSET_TEST_SOCKETIO_CLIENT"

func TestTheOfficialClient(t *testing.T) {
	t.Parallel()
	for name, transports := range map[string][]string{
		"websocket": {socketio.WebSocket},
		"polling":   {socketio.Polling},
		"upgrade":   {socketio.Polling, socketio.WebSocket},
	} {
		t.Run(name, func(t *testing.T) { t.Parallel(); testTheOfficialClient(t, transports) })
	}
}

func testTheOfficialClient(t *testing.T, transports []string) {
	folder := os.Getenv(envClient)
	if folder == "" {
		t.Skip("set " + envClient)
	}
	b := &between{}
	var s *socketio.Server
	s = socketio.New(socketio.Options{Broadcaster: b, SignIn: signIn, Message: chooses(&s)})
	s.Listen()
	b.ready()

	const events, losses = 5000, 40
	var mu sync.Mutex
	count := 0
	mux := http.NewServeMux()
	mux.Handle("/socket.io/", s)
	mux.HandleFunc("POST /send", func(http.ResponseWriter, *http.Request) { send(t, s, "Hello", "ann") })
	mux.HandleFunc("POST /lose", func(http.ResponseWriter, *http.Request) { b.lost(); b.ready() })
	mux.HandleFunc("POST /end", func(w http.ResponseWriter, r *http.Request) { _ = s.Disconnect(r.Context(), []string{"ann"}) })
	mux.HandleFunc("POST /state", func(w http.ResponseWriter, _ *http.Request) { mu.Lock(); defer mu.Unlock(); fmt.Fprint(w, count) })
	mux.HandleFunc("POST /storm", func(_ http.ResponseWriter, r *http.Request) {
		for i := range events {
			mu.Lock()
			count++
			n := count
			mu.Unlock()
			if err := s.Send(r.Context(), []string{"ann"}, "Count", n); err != nil {
				t.Error(err)
			}
			if i%(events/losses) == 0 {
				b.lost()
				b.ready()
			}
			time.Sleep(200 * time.Microsecond)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	cmd := exec.CommandContext(t.Context(), "node", append([]string{"testdata/client.mjs", folder, server.URL}, transports...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	last := transports[len(transports)-1]
	want := `{"step":"refused","value":["sign in first",false]}
{"step":"event","value":[{"n":1}]}
{"step":"lost","value":"transport"}
{"step":"again","value":false}
{"step":"answer","value":null}
{"step":"transport","value":"` + last + `"}
{"step":"ended","value":["io server disconnect",false]}
{"step":"storm","value":{"gaps":0,"behind":0}}
`
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}
