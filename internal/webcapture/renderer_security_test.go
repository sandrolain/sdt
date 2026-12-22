package webcapture

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
)

func TestRendererRoutesPageThroughProxyAndBlocksLoopbackSubresource(t *testing.T) {
	var privateRequests atomic.Int32
	var target *httptest.Server
	target = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/private" {
			privateRequests.Add(1)
			_, _ = w.Write([]byte("private response"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Proxy fixture</title></head><body><main><p>Public page content.</p></main><img src="http://` + strings.TrimPrefix(target.URL, "http://") + `/private"></body></html>`))
	}))
	defer target.Close()

	proxy, err := startBrowserProxyWith(false, browserProxyResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(target.URL, "http://"))
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	renderer, err := newRendererWithProxy(ctx, 10*time.Second, proxy)
	if err != nil {
		closeBrowserProxy(t, proxy)
		t.Skipf("headless Chrome is unavailable in this environment: %v", err)
	}
	defer renderer.Close()

	page, err := renderer.Render(ctx, "http://example.test/", "")
	if err != nil {
		t.Fatalf("render public fixture: %v", err)
	}
	if page.Title != "Proxy fixture" || !strings.Contains(page.Content, "Public page content.") {
		t.Fatalf("rendered page = %#v", page)
	}
	slowContext, stopSlow := context.WithTimeout(ctx, 300*time.Millisecond)
	defer stopSlow()
	if _, err := renderer.Render(slowContext, "http://example.test/slow", ""); err == nil {
		t.Fatal("timed-out navigation unexpectedly succeeded")
	}
	if privateRequests.Load() != 0 {
		t.Fatalf("loopback subresource reached local server %d time(s)", privateRequests.Load())
	}
	if _, err := renderer.Render(ctx, target.URL, ""); err == nil {
		t.Fatal("loopback main-frame navigation was captured as successful content")
	}
	if _, err := renderer.Render(ctx, "https"+strings.TrimPrefix(target.URL, "http"), ""); err == nil {
		t.Fatal("loopback HTTPS navigation was captured as successful content")
	}
	if privateRequests.Load() != 0 {
		t.Fatalf("loopback navigation reached local server %d time(s)", privateRequests.Load())
	}
}

func TestNewRendererReturnsCanceledStartupContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewRenderer(ctx, false, time.Second); err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Fatalf("NewRenderer() error = %v, want canceled context", err)
	}
}

func TestDestinationDenialSignalsAreBoundedAndHeaderSpecific(t *testing.T) {
	if !hasDestinationDeniedHeader(network.Headers{"x-sdt-destination-denied": "1"}) {
		t.Fatal("case-insensitive destination denial header was missed")
	}
	for _, headers := range []network.Headers{{"X-SDT-Destination-Denied": "0"}, {"X-Other": "1"}} {
		if hasDestinationDeniedHeader(headers) {
			t.Errorf("unrelated denial header accepted: %v", headers)
		}
	}
	frames := make(chan error, 1)
	sendDestinationError(frames, errors.New("first"))
	sendDestinationError(frames, errors.New("second"))
	if got := (<-frames).Error(); got != "first" {
		t.Fatalf("first destination error = %q", got)
	}
	select {
	case err := <-frames:
		t.Fatalf("bounded error queue retained second error: %v", err)
	default:
	}
}

func TestBrowserProxyCloseFallsBackWhenShutdownContextIsDone(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		select {
		case <-release:
		case <-time.After(15 * time.Second):
			t.Error("handler was not released")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	proxy := &browserProxy{server: server.Config, address: server.Listener.Addr().String()}
	client := &http.Client{Timeout: 10 * time.Second}
	responseDone := make(chan error, 1)
	go func() {
		response, err := client.Get(proxy.URL()) // #nosec G107 -- Loopback-only test exercises shutdown with one active request.
		if err == nil {
			_ = response.Body.Close()
		}
		responseDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not reach the handler")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := proxy.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("proxy shutdown error = %v, want canceled context", err)
	}
	// The active connection must close while the handler is still blocked.
	select {
	case err := <-responseDone:
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("active request error = %v, want forced connection close", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("proxy shutdown left the active connection open")
	}
}

func TestRendererDoesNotSendWebRTCUDPOutsideProxy(t *testing.T) {
	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpListener.Close()
	udpResult := make(chan string, 1)
	go func() {
		buffer := make([]byte, 2048)
		count, _, err := udpListener.ReadFrom(buffer)
		if err != nil {
			udpResult <- ""
			return
		}
		udpResult <- fmt.Sprintf("%x", buffer[:count])
	}()
	udpListener.SetReadDeadline(time.Now().Add(10 * time.Second))

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<html><head><title>WebRTC fixture</title></head><body><main>WebRTC check<p id="rtc"></p></main><script>
(async () => {
 if (!window.RTCPeerConnection) { document.querySelector("#rtc").textContent = "WebRTC disabled"; document.body.dataset.iceComplete = "webrtc-disabled"; return; }
 const pc = new RTCPeerConnection({iceServers: [{urls: "stun:127.0.0.1:%d"}]});
 pc.createDataChannel("probe");
 await pc.setLocalDescription(await pc.createOffer());
 if (pc.iceGatheringState !== "complete") await new Promise(resolve => {
   pc.addEventListener("icegatheringstatechange", () => { if (pc.iceGatheringState === "complete") resolve(); });
   setTimeout(resolve, 3000);
 });
 document.querySelector("#rtc").textContent = "ICE gathering complete";
 document.body.dataset.iceComplete = "true";
})();
</script></body></html>`, udpListener.LocalAddr().(*net.UDPAddr).Port)
	}))
	defer target.Close()
	proxy, err := startBrowserProxyWith(false, browserProxyResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(target.URL, "http://"))
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	renderer, err := newRendererWithProxy(ctx, 10*time.Second, proxy)
	if err != nil {
		closeBrowserProxy(t, proxy)
		t.Skipf("headless Chrome is unavailable in this environment: %v", err)
	}
	defer renderer.Close()
	page, err := renderer.Render(ctx, "http://example.test/webrtc", "")
	if err != nil {
		t.Fatalf("render WebRTC fixture: %v", err)
	}
	if !strings.Contains(page.Content, "WebRTC disabled") {
		t.Fatalf("WebRTC remained available to the rendered page: %q", page.Content)
	}
	_ = udpListener.SetReadDeadline(time.Now())
	select {
	case packet := <-udpResult:
		if packet != "" {
			t.Fatalf("Chrome sent non-proxied WebRTC UDP packet to loopback: %s", packet)
		}
	case <-time.After(time.Second):
		t.Fatal("UDP listener did not stop after deadline")
	}
}
