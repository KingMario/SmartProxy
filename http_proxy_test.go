package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func proxyStream(t *testing.T) (net.Conn, *bufio.Reader) {
	t.Helper()
	addr := strings.TrimPrefix(testHTTPProxy(t, &ProxyServer{zeroConfig: true}, false), "http://")
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(4 * time.Second))
	return c, bufio.NewReader(c)
}

func readProxyResponse(t *testing.T, br *bufio.Reader, status int) *http.Response {
	t.Helper()
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != status {
		t.Fatalf("status %d, want %d", res.StatusCode, status)
	}
	return res
}

func TestProxyPipelinedOrigins(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != "/a%2Fb?x=1&x=2" || r.Header.Get("Cookie") != "test=yes" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("changed request or origin credentials")
		}
		for _, h := range []string{"X-Hop", "Proxy-Authorization", "Proxy-Connection", "X-Forwarded-For"} {
			if r.Header.Get(h) != "" {
				t.Errorf("leaked %s", h)
			}
		}
		w.Header().Set("Connection", "close, X-Hop")
		w.Header().Set("X-Hop", "remove")
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		io.WriteString(w, "first")
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "second") }))
	defer second.Close()
	c, br := proxyStream(t)
	fmt.Fprintf(c, "GET %s/a%%2Fb?x=1&x=2 HTTP/1.1\r\nHost: ignored.test\r\nConnection: keep-alive, X-Hop\r\nX-Hop: remove\r\nProxy-Authorization: Basic test\r\nAuthorization: Bearer test\r\nCookie: test=yes\r\n\r\nGET %s/ HTTP/1.1\r\nHost: ignored.test\r\nConnection: close\r\n\r\n", first.URL, second.URL)
	for i, want := range []string{"first", "second"} {
		res := readProxyResponse(t, br, 200)
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(body) != want || res.Close != (i == 1) || res.Header.Get("X-Hop") != "" {
			t.Fatalf("response %d %q close=%v err=%v", i, body, res.Close, err)
		}
		if i == 0 && len(res.Cookies()) != 2 {
			t.Error("cookies lost")
		}
	}
}

func TestProxyChunkedContinueTrailers(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "hello" || r.Trailer.Get("X-End") != "yes" {
			t.Errorf("upload %q trailer %v err %v", data, r.Trailer, err)
		}
		w.Header().Set("Trailer", "X-Result")
		io.WriteString(w, "ok")
		w.(http.Flusher).Flush()
		w.Header().Set("X-Result", "done")
	}))
	defer origin.Close()
	c, br := proxyStream(t)
	fmt.Fprintf(c, "POST %s/ HTTP/1.1\r\nHost: test\r\nExpect: 100-continue\r\nTransfer-Encoding: chunked\r\nTrailer: X-End\r\n\r\n", origin.URL)
	readProxyResponse(t, br, 100).Body.Close()
	io.WriteString(c, "5\r\nhello\r\n0\r\nX-End: yes\r\n\r\n")
	res := readProxyResponse(t, br, 200)
	data, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || string(data) != "ok" || res.Trailer.Get("X-Result") != "done" {
		t.Fatalf("response %q trailer %v err %v", data, res.Trailer, err)
	}
}

func TestProxyUpgradeAndConnect(t *testing.T) {
	for _, upgrade := range []bool{true, false} {
		t.Run(fmt.Sprintf("upgrade=%v", upgrade), func(t *testing.T) {
			origin, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer origin.Close()
			go func() {
				s, err := origin.Accept()
				if err != nil {
					return
				}
				defer s.Close()
				s.SetDeadline(time.Now().Add(4 * time.Second))
				br := bufio.NewReader(s)
				if upgrade {
					r, err := http.ReadRequest(br)
					if err != nil || r.Header.Get("Upgrade") != "websocket" {
						return
					}
					io.WriteString(s, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
				}
				io.CopyN(s, br, 4)
			}()
			c, br := proxyStream(t)
			addr := origin.Addr().String()
			if upgrade {
				fmt.Fprintf(c, "GET http://%s/ HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", addr, addr)
				readProxyResponse(t, br, 101)
				io.WriteString(c, "ping")
			} else {
				fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\nping", addr, addr)
				readProxyResponse(t, br, 200)
			}
			buf := make([]byte, 4)
			if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
				t.Fatalf("echo %q %v", buf, err)
			}
		})
	}
}

func TestConnectionFieldsFragmentedAfterEarlyHints(t *testing.T) {
	var f responseFields
	f.beginResponse()
	raw := "HTTP/1.1 103 Early Hints\r\nConnection: X-Keep\r\n\r\nHTTP/1.1 200 OK\r\nConnection: close, X-Hop\r\nConnection: X-Second\r\n\r\nConnection: X-Keep\r\n"
	for i := range raw {
		f.inspect([]byte{raw[i]})
	}
	res := &http.Response{Close: true, Header: http.Header{"X-Keep": {"yes"}, "X-Hop": {"no"}, "X-Second": {"no"}}}
	f.stripConnectionFields(res)
	if len(res.Header) != 1 || res.Header.Get("X-Keep") != "yes" {
		t.Fatal(res.Header)
	}
}
