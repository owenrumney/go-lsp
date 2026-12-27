package debugui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestAllowLoopbackOrigin(t *testing.T) {
	tests := []struct {
		origin string
		want   bool
	}{
		{"", true}, // non-browser clients send no Origin
		{"http://localhost:7100", true},
		{"http://127.0.0.1:7100", true},
		{"http://[::1]:7100", true},
		{"http://evil.example.com", false},
		{"http://192.168.1.20:7100", false},
		{"not a url\x7f://", false},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodGet, "/ws", nil)
		if tt.origin != "" {
			r.Header.Set("Origin", tt.origin)
		}
		if got := allowLoopbackOrigin(r); got != tt.want {
			t.Errorf("allowLoopbackOrigin(origin=%q) = %v, want %v", tt.origin, got, tt.want)
		}
	}
}

func TestNewNormalizesWildcardAddrToLoopback(t *testing.T) {
	d := New(":0", NewRecorder())
	if d.srv.Addr != "127.0.0.1:0" {
		t.Errorf("addr = %q, want 127.0.0.1:0", d.srv.Addr)
	}

	d = New("0.0.0.0:7100", NewRecorder())
	if d.srv.Addr != "0.0.0.0:7100" {
		t.Errorf("explicit host must be preserved, got %q", d.srv.Addr)
	}
}

func TestPagesClampNegativeOffset(t *testing.T) {
	rec := NewRecorder()
	rec.Store().Add("client→server", []byte(`{"method":"m"}`))
	rec.LogStore().Add("info", "hello")
	d := New(":0", rec)

	for _, path := range []string{"/api/messages", "/api/logs"} {
		w := httptest.NewRecorder()
		d.srv.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?offset=-1", nil))

		var got []json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(got) != 1 {
			t.Errorf("%s returned %d entries, want 1", path, len(got))
		}
	}
}

func TestRingAllIsOldestFirstAfterWrap(t *testing.T) {
	r := newRing[int](3)
	for range 5 {
		r.add(func(id int) int { return id })
	}
	if got := r.All(); !slices.Equal(got, []int{2, 3, 4}) {
		t.Errorf("All() = %v, want [2 3 4]", got)
	}
}

func TestRingEntriesPagesOldestFirstAfterWrap(t *testing.T) {
	r := newRing[int](3)
	for range 5 {
		r.add(func(id int) int { return id })
	}
	if got := r.Entries(0, 2); !slices.Equal(got, []int{2, 3}) {
		t.Errorf("Entries(0, 2) = %v, want [2 3]", got)
	}
	if got := r.Entries(2, 2); !slices.Equal(got, []int{4}) {
		t.Errorf("Entries(2, 2) = %v, want [4]", got)
	}
}
