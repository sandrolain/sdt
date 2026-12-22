package webcapture

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/sandrolain/sdt/cli/utils/crawler"
)

const renderedHTMLExpression = `new Promise(resolve => {
	const started = Date.now();
	let quietTimer;
	let settled = false;
	const finish = () => {
		if (settled) return;
		settled = true;
		clearInterval(deadline);
		clearTimeout(quietTimer);
		observer.disconnect();
		resolve(document.documentElement.outerHTML);
	};
	const scheduleQuiet = () => {
		clearTimeout(quietTimer);
		if (document.readyState === "complete") quietTimer = setTimeout(finish, 750);
	};
	const observer = new MutationObserver(scheduleQuiet);
	observer.observe(document.documentElement, {subtree: true, childList: true, attributes: true, characterData: true});
	window.addEventListener("load", scheduleQuiet, {once: true});
	const deadline = setInterval(() => {
		if (Date.now() - started >= 10000) {
			clearInterval(deadline);
			finish();
		}
	}, 100);
	scheduleQuiet();
})`

const disableWebRTCExpression = `for (const name of ["RTCPeerConnection", "webkitRTCPeerConnection"]) {
  Object.defineProperty(window, name, {configurable: false, writable: false, value: undefined});
}`

type Renderer struct {
	allocatorCancel context.CancelFunc
	browserCancel   context.CancelFunc
	browserContext  context.Context
	proxy           *browserProxy
	timeout         time.Duration
}

func NewRenderer(ctx context.Context, allowPrivate bool, timeout time.Duration) (*Renderer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	proxy, err := startBrowserProxy(allowPrivate)
	if err != nil {
		return nil, err
	}
	return newRendererWithProxy(ctx, timeout, proxy)
}

func newRendererWithProxy(ctx context.Context, timeout time.Duration, proxy *browserProxy) (*Renderer, error) {
	allocatorOptions := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-quic", true),
		chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"),
		chromedp.Flag("dns-prefetch-disable", true),
		chromedp.Flag("proxy-server", proxy.URL()),
		chromedp.Flag("proxy-bypass-list", "<-loopback>"),
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"),
	)
	allocatorContext, allocatorCancel := chromedp.NewExecAllocator(ctx, allocatorOptions...)
	browserContext, browserCancel := chromedp.NewContext(allocatorContext)
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	renderer := &Renderer{allocatorCancel: allocatorCancel, browserCancel: browserCancel, browserContext: browserContext, proxy: proxy, timeout: timeout}
	if _, err := chromedp.Run(browserContext, chromedp.Navigate("about:blank")); err != nil {
		renderer.Close()
		return nil, fmt.Errorf("start headless Chrome (install Chrome or Chromium and ensure its executable is on PATH): %w", err)
	}
	return renderer, nil
}

func (r *Renderer) Render(ctx context.Context, rawURL, userAgent string) (crawler.Page, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pageContext, pageCancel := chromedp.NewContext(r.browserContext, chromedp.WithNewBrowserContext())
	defer pageCancel()
	stopOnCancel := context.AfterFunc(ctx, pageCancel)
	defer stopOnCancel()
	pageContext, timeoutCancel := context.WithTimeout(pageContext, r.timeout)
	defer timeoutCancel()
	destinationErrors := make(chan error, 1)
	var actions []chromedp.Action[chromedp.Void]
	actions = append(actions, destinationErrorWatcher(destinationErrors))
	actions = append(actions, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		_, err := cdp.Call(ctx, target, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: disableWebRTCExpression})
		return err
	}))
	if userAgent != "" {
		actions = append(actions, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: userAgent})
			return err
		}))
	}
	actions = append(actions, chromedp.Navigate(rawURL))
	if err := chromedp.Do(pageContext, actions...); err != nil {
		return crawler.Page{}, fmt.Errorf("navigate rendered page: %w", err)
	}
	currentURL, err := chromedp.Run(pageContext, chromedp.Location())
	if err != nil {
		return crawler.Page{}, fmt.Errorf("read rendered page URL: %w", err)
	}
	if strings.HasPrefix(currentURL, "chrome-error://") {
		return crawler.Page{}, fmt.Errorf("%s could not load %s", "Chrome", rawURL)
	}
	html, err := chromedp.Run(pageContext, chromedp.Evaluate[string](renderedHTMLExpression, chromedp.EvalAwaitPromise))
	if err != nil {
		return crawler.Page{}, fmt.Errorf("read rendered page: %w", err)
	}
	select {
	case err := <-destinationErrors:
		return crawler.Page{}, err
	default:
	}
	return crawler.PageFromHTML(rawURL, html)
}

func destinationErrorWatcher(destinationErrors chan error) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		responses := cdp.Events(ctx, target, network.ResponseReceived)
		failures := cdp.Events(ctx, target, network.LoadingFailed)
		go func() {
			for event, err := range responses {
				if err != nil {
					return
				}
				if event.Type == network.ResourceTypeDocument && hasDestinationDeniedHeader(event.Response.Headers) {
					sendDestinationError(destinationErrors, fmt.Errorf("browser destination denied by proxy: %s", event.Response.URL))
				}
			}
		}()
		go func() {
			for event, err := range failures {
				if err != nil {
					return
				}
				if event.Type == network.ResourceTypeDocument && !event.Canceled && event.ErrorText != "net::ERR_ABORTED" {
					sendDestinationError(destinationErrors, fmt.Errorf("browser navigation failed: %s", event.ErrorText))
				}
			}
		}()
		_, err := cdp.Call(ctx, target, network.Enable, network.EnableParams{})
		return err
	})
}

func sendDestinationError(destinationErrors chan error, err error) {
	select {
	case destinationErrors <- err:
	default:
	}
}

func hasDestinationDeniedHeader(headers network.Headers) bool {
	for name, value := range headers {
		if strings.EqualFold(name, "X-SDT-Destination-Denied") && fmt.Sprint(value) == "1" {
			return true
		}
	}
	return false
}

func (r *Renderer) Close() {
	if r == nil {
		return
	}
	if r.browserCancel != nil {
		r.browserCancel()
	}
	if r.allocatorCancel != nil {
		r.allocatorCancel()
	}
	if r.proxy != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := r.proxy.Close(ctx)
		_ = err
	}
}
