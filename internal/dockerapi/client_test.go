package dockerapi

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	})
}

func TestNegotiatesTheAPIVersion(t *testing.T) {
	for _, tc := range []struct{ server, min, want string }{
		{"1.57", "1.44", "/v1.47/volumes"}, // newer than this client knows
		{"1.41", "1.12", "/v1.41/volumes"}, // older engine
		{"1.60", "1.50", "/v1.50/volumes"}, // dropped what this client knows
	} {
		var got string
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/version" {
				_, _ = w.Write([]byte(`{"ApiVersion":"` + tc.server + `","MinAPIVersion":"` + tc.min + `"}`))
				return
			}
			got = r.URL.Path
			_, _ = w.Write([]byte(`{"Volumes":[{"Name":"a"}]}`))
		})
		v, err := c.Volumes(context.Background())
		if err != nil || len(v) != 1 || got != tc.want {
			t.Errorf("server %s: path = %s, volumes = %v, err = %v; want %s", tc.server, got, v, err, tc.want)
		}
	}
}

func TestErrorsKeepTheEngineMessage(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"ApiVersion":"1.47"}`))
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"volume is in use"}`))
	})
	err := c.RemoveVolume(context.Background(), "a")
	if !IsConflict(err) || err.Error() != "volume is in use" {
		t.Errorf("err = %v", err)
	}
}

func frame(stream byte, payload string) []byte {
	n := len(payload)
	return append([]byte{stream, 0, 0, 0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, payload...)
}

func TestParseLogs(t *testing.T) {
	var b bytes.Buffer
	b.Write(frame(1, "2026-12-30T10:00:00.5Z first\n"))
	b.Write(frame(2, "2026-12-30T10:00:01Z half "))
	b.Write(frame(2, "line\n"))
	b.Write(frame(1, "2026-12-30T10:00:02Z no newline"))
	got, err := parseLogs(&b, false)
	if err != nil || len(got) != 3 {
		t.Fatalf("lines = %+v, err = %v", got, err)
	}
	if got[0].Text != "first" || got[0].Stderr || got[1].Text != "half line" || !got[1].Stderr || got[2].Text != "no newline" {
		t.Errorf("lines = %+v", got)
	}
	tty, err := parseLogs(bytes.NewBufferString("2026-12-30T10:00:00Z hello\r\n"), true)
	if err != nil || len(tty) != 1 || tty[0].Text != "hello" {
		t.Errorf("tty lines = %+v, err = %v", tty, err)
	}
}
