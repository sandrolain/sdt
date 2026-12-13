package webcapture

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/cli/utils/converter"
	"github.com/sandrolain/sdt/cli/utils/crawler"
)

type Options struct {
	PublicWeb           bool
	HTTPClient          *http.Client
	URL                 string
	UserAgent           string
	TimeoutSeconds      int
	DownloadDocuments   bool
	NoFrontmatter       bool
	NoTitle             bool
	MaxDocumentBytes    int
	HostPacer           *HostPacer
	AllowPrivateNetwork bool
	Renderer            *Renderer
}

type Result struct {
	Page      crawler.Page
	SavedAt   string
	Markdown  string
	Documents []crawler.Document
	Errors    int64
	Refused   int64
}

type frontmatterData struct {
	URL         string `yaml:"url"`
	Title       string `yaml:"title"`
	SavedAt     string `yaml:"saved_at"`
	Date        string `yaml:"date,omitempty"`
	Description string `yaml:"description,omitempty"`
	Keywords    string `yaml:"keywords,omitempty"`
	Author      string `yaml:"author,omitempty"`
}

func CaptureSingle(ctx context.Context, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	client := opts.HTTPClient
	if opts.PublicWeb {
		parsed, err := url.Parse(opts.URL)
		if err != nil {
			return Result{}, err
		}
		if err := validatePublicURLWithPolicy(parsed, opts.AllowPrivateNetwork); err != nil {
			return Result{}, err
		}
		// Public-web captures must always use the guarded transport. Do not allow
		// an injected client to bypass destination validation.
		client = NewPublicClient(PublicClientOptions{Timeout: time.Duration(opts.TimeoutSeconds) * time.Second, Pacer: opts.HostPacer, AllowPrivateNetwork: opts.AllowPrivateNetwork})
	}
	conv, err := converter.NewConverter(converter.Options{})
	if err != nil {
		return Result{}, err
	}
	var page *crawler.Page
	var documents []crawler.Document
	var errorsSeen, refused int64
	if opts.Renderer != nil {
		renderedPage, err := opts.Renderer.Render(ctx, opts.URL, opts.UserAgent)
		if err != nil {
			return Result{}, err
		}
		page = &renderedPage
	} else {
		c, err := crawler.NewCrawler(opts.URL, crawler.Options{
			MaxDepth: 1, UserAgent: opts.UserAgent, SinglePage: true,
			DownloadDocuments: opts.DownloadDocuments, RequestTimeout: opts.TimeoutSeconds,
			MaxDocumentBytes: opts.MaxDocumentBytes, Silent: true, HTTPClient: client,
			RespectRobotsTxt: opts.PublicWeb,
		})
		if err != nil {
			return Result{}, err
		}
		c.OnPage(func(p crawler.Page) { page = &p })
		c.OnDocument(func(doc crawler.Document) { documents = append(documents, doc) })
		if err := c.StartContext(ctx); err != nil {
			return Result{}, err
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		errorsSeen, refused = c.Errors(), c.RefusedDocuments()
	}
	if page == nil {
		return Result{}, fmt.Errorf("no content received from %s", opts.URL)
	}
	markdown, err := conv.Convert(page.Content)
	if err != nil {
		return Result{}, err
	}
	if !opts.NoTitle && page.Title != "" && !strings.HasPrefix(strings.TrimSpace(markdown), "# ") {
		markdown = fmt.Sprintf("# %s\n\n%s", page.Title, markdown)
	}
	now := time.Now().UTC()
	savedAt := now.Format(time.RFC3339)
	if !opts.NoFrontmatter {
		fm, err := yaml.Marshal(frontmatterData{URL: page.URL, Title: page.Title, SavedAt: savedAt, Date: page.Date, Description: page.Description, Keywords: page.Keywords, Author: page.Author})
		if err != nil {
			return Result{}, err
		}
		markdown = "---\n" + string(fm) + "---\n\n" + markdown
	}
	return Result{Page: *page, SavedAt: savedAt, Markdown: markdown, Documents: documents, Errors: errorsSeen, Refused: refused}, nil
}
