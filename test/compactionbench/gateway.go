// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"time"
)

// The model SDK requires an HTTP base URL. Only the host serving the mounted
// Unix socket has a real key. The task process uses a dummy credential.
func startGateway(socket string) (*http.Server, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	server := &http.Server{
		Addr: listener.Addr().String(), ReadHeaderTimeout: 10 * time.Second,
		Handler: &httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(r *httputil.ProxyRequest) {
				r.Out.URL.Scheme, r.Out.URL.Host = "http", "budget"
				r.Out.Header.Del("Authorization")
			},
		},
	}
	go server.Serve(listener)
	return server, nil
}
