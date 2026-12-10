//go:build linux

package ipcheck

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestSourceBindingForHTTPAndTCP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/echo", http.StatusFound)
			return
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			http.Error(w, "bad peer address", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, host)
	}))
	defer server.Close()
	for _, expected := range []string{"127.0.0.2", "127.0.0.3"} {
		ctx, done := WithSource(t.Context(), netip.MustParseAddr(expected))
		reply, err := fetch(ctx, server.URL+"/redirect", reqOpt{})
		if err != nil || reply.Body != expected {
			done()
			t.Fatalf("bound HTTP source %s: reply=%+v err=%v", expected, reply, err)
		}
		reply, err = fetch(ctx, server.URL+"/redirect", reqOpt{noRedir: true})
		if err != nil || reply.Status != http.StatusFound {
			done()
			t.Fatalf("bound HTTP client followed a disabled redirect: %+v %v", reply, err)
		}
		conn, err := DialFromSource(ctx, "tcp4", server.Listener.Addr().String(), time.Second)
		done()
		if err != nil {
			t.Fatal(err)
		}
		actual := conn.LocalAddr().(*net.TCPAddr).IP.String()
		conn.Close()
		if actual != expected {
			t.Fatalf("bound TCP source = %s, want %s", actual, expected)
		}
	}
}
