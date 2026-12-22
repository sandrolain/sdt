package webcapture

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/elazarl/goproxy"
)

type browserProxy struct {
	server   *http.Server
	listener net.Listener
	address  string
}

func startBrowserProxy(allowPrivate bool) (*browserProxy, error) {
	return startBrowserProxyWith(allowPrivate, net.DefaultResolver, (&net.Dialer{}).DialContext)
}

func startBrowserProxyWith(allowPrivate bool, resolver publicResolver, dial publicDialContext) (*browserProxy, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for browser proxy: %w", err)
	}

	options := PublicClientOptions{AllowPrivateNetwork: allowPrivate}
	guardedDial := publicDialer(options, resolver, dial)
	proxy := goproxy.NewProxyHttpServer()
	proxy.Verbose = false
	proxy.Logger = log.New(io.Discard, "", 0)
	proxy.Tr = newPublicTransport(options, resolver, dial)
	proxy.ConnectDialWithReq = func(req *http.Request, network, address string) (net.Conn, error) {
		return guardedDial(req.Context(), network, address)
	}
	proxy.OnRequest().DoFunc(func(req *http.Request, _ *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		if err := validatePublicURLWithPolicy(req.URL, allowPrivate); err != nil {
			response := goproxy.NewResponse(req, goproxy.ContentTypeText, http.StatusForbidden, "destination denied")
			response.Header.Set("X-SDT-Destination-Denied", "1")
			return nil, response
		}
		return req, nil
	})
	proxy.OnRequest().HandleConnectFunc(func(host string, _ *goproxy.ProxyCtx) (*goproxy.ConnectAction, string) {
		target := &url.URL{Scheme: "https", Host: host}
		if err := validatePublicURLWithPolicy(target, allowPrivate); err != nil {
			return goproxy.RejectConnect, ""
		}
		return goproxy.OkConnect, host
	})

	server := &http.Server{Handler: proxy, ReadHeaderTimeout: 5 * time.Second}
	result := &browserProxy{server: server, listener: listener, address: listener.Addr().String()}
	go func() {
		err := server.Serve(listener)
		_ = err
	}()
	return result, nil
}

func (p *browserProxy) URL() string {
	return "http://" + p.address
}

func (p *browserProxy) Close(ctx context.Context) error {
	if err := p.server.Shutdown(ctx); err != nil {
		closeErr := p.server.Close()
		_ = closeErr
		return err
	}
	return nil
}
