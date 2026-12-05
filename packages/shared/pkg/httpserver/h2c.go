package httpserver

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/http2"
)

const (
	h2cUpgradeBodyLimit = 1 << 20 // 1 MiB
)

// ConfigureH2C wraps server's handler with H2C support using server timeouts.
func ConfigureH2C(server *http.Server) {
	handler := server.Handler
	if handler == nil {
		handler = http.DefaultServeMux
	}

	h2Server := newHTTP2Server()
	if err := http2.ConfigureServer(server, h2Server); err != nil {
		panic(err)
	}

	h2c := &h2cServer{server: h2Server, handler: handler}
	// MaxBytesHandler needs the original writer's private requestTooLarge hook.
	upgradeHandler := http.MaxBytesHandler(http.HandlerFunc(h2c.serveUpgrade), h2cUpgradeBodyLimit)

	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isH2CUpgrade(r.Header) {
			upgradeHandler.ServeHTTP(w, r)

			return
		}
		if r.Method == "PRI" && len(r.Header) == 0 && r.URL.Path == "*" && r.Proto == "HTTP/2.0" {
			h2c.servePriorKnowledge(w, r)

			return
		}

		handler.ServeHTTP(w, r)
	})
}

// h2cServer takes over h2c connections itself instead of using x/net's h2c
// handler, which hands ServeConn the request's server as its base config.
// Since Go 1.27, x/net/http2 serves such a connection on a copy of that server
// that Shutdown never reaches. Without a base config the connection is served
// by the server ConfigureServer registered, whose Shutdown sends GOAWAY.
type h2cServer struct {
	server  *http2.Server
	handler http.Handler
}

// servePriorKnowledge serves a connection whose client sent the HTTP/2 preface
// (RFC 9113 Section 3.3); net/http has already read its "PRI" request line.
func (s *h2cServer) servePriorKnowledge(w http.ResponseWriter, r *http.Request) {
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()

	const prefaceTail = "SM\r\n\r\n"
	tail := make([]byte, len(prefaceTail))
	if _, err := io.ReadFull(rw, tail); err != nil || string(tail) != prefaceTail {
		return
	}

	s.server.ServeConn(newBufConn(conn, rw), &http2.ServeConnOpts{
		Context:          r.Context(),
		Handler:          s.handler,
		SawClientPreface: true,
	})
}

// serveUpgrade serves an HTTP/1.1 request that asks to upgrade to h2c
// (RFC 7540 Section 3.2). Its body is read up front so the upgraded
// connection can replay it as stream 1.
func (s *h2cServer) serveUpgrade(w http.ResponseWriter, r *http.Request) {
	settings, err := h2cSettings(r.Header)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)

		return
	}

	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)

		return
	}
	defer conn.Close()

	if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: h2c\r\n\r\n"); err != nil {
		return
	}

	s.server.ServeConn(newBufConn(conn, rw), &http2.ServeConnOpts{
		Context:        r.Context(),
		Handler:        s.handler,
		UpgradeRequest: r,
		Settings:       settings,
	})
}

func h2cSettings(header http.Header) ([]byte, error) {
	values := header.Values("HTTP2-Settings")
	if len(values) != 1 {
		return nil, fmt.Errorf("expected one HTTP2-Settings header, got %d", len(values))
	}

	settings, err := base64.RawURLEncoding.DecodeString(values[0])
	if err != nil {
		return nil, errors.Join(errors.New("decode HTTP2-Settings"), err)
	}

	return settings, nil
}

// newBufConn flushes rw and returns a connection that first yields whatever
// the hijacked reader had already buffered.
func newBufConn(conn net.Conn, rw *bufio.ReadWriter) net.Conn {
	_ = rw.Flush()
	if rw.Reader.Buffered() == 0 {
		return conn
	}

	return &bufConn{Conn: conn, buffered: rw.Reader}
}

type bufConn struct {
	net.Conn

	buffered *bufio.Reader
}

func (c *bufConn) Read(p []byte) (int, error) {
	if c.buffered == nil {
		return c.Conn.Read(p)
	}

	n := c.buffered.Buffered()
	if n == 0 {
		c.buffered = nil

		return c.Conn.Read(p)
	}

	return c.buffered.Read(p[:min(n, len(p))])
}

func newHTTP2Server() *http2.Server {
	return &http2.Server{
		MaxConcurrentStreams:         100,
		ReadIdleTimeout:              30 * time.Second,
		PingTimeout:                  15 * time.Second,
		WriteByteTimeout:             30 * time.Second,
		MaxUploadBufferPerConnection: 1 << 20,
		MaxUploadBufferPerStream:     1 << 20,
	}
}

func isH2CUpgrade(header http.Header) bool {
	return httpguts.HeaderValuesContainsToken(header["Upgrade"], "h2c") &&
		httpguts.HeaderValuesContainsToken(header["Connection"], "HTTP2-Settings")
}
