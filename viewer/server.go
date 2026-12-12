package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/corpus"
	"github.com/sandrolain/sdt/internal/ctxrel"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/graph"
	"github.com/sandrolain/sdt/internal/search"
	"github.com/sandrolain/sdt/internal/semantic"
)

const (
	// markdownExt, canvasExt and mermaidExt are the served corpus extensions.
	markdownExt = ".md"
	canvasExt   = ".canvas"
	mermaidExt  = ".mmd"
	// errNotFound is the opaquely-shared 404 body across doc/wiki endpoints.
	errNotFound = "not found"
)

// imageContentTypes allowlists the image extensions served by /api/file; any
// other extension is a 404 so the endpoint cannot expose arbitrary corpus files.
var imageContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
}

// indexHTML is the fallback shell served at / when the embedded SPA is
// unavailable; assets.go embeds the web/dist build that replaces it.
const indexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>sdtviewer</title>
</head>
<body>
<h1>sdtviewer</h1>
<p>SPA placeholder — the web/ build is embedded in a later phase.</p>
</body>
</html>`

// server is the read-only httper of the corpus under root. corpus is the
// served subtree (root/context); everything else under root is out of scope.
type server struct {
	root          string
	corpus        string
	wiki          *contextwiki.Builder
	wikiPageGraph *graph.Graph
	wikiEdgeList  []graphEdge
	srch          *search.Index
	srchMu        sync.RWMutex
	backlinks     *backlinkIndex
	tree          []treeEntry
	treeMu        sync.RWMutex
	semOpts       semanticOptions
	sem           *semantic.Index
	semMu         sync.RWMutex
	semBuildMu    sync.Mutex
	spa           http.Handler
	broker        *broker
	watcher       *fsnotify.Watcher
	// cmd runs the sanctioned document-state mutators; nil means the viewer is
	// read-only (decision 0027).
	cmd *delegator
	// writeReason explains why cmd is nil, for the capability probe.
	writeReason string
	// agent is the ACP bridge: created inert, usable only once the user activates
	// it, and its own reason for being unavailable when the bind host is not
	// loopback. agentMu guards the open streams and which conversation is current.
	// agentCommand is the argv the project declared in .sdt.yaml, empty when it
	// declared none: sdtagent starts that command and never one a request names.
	// agentModels is the model list the same declaration names, empty when it names
	// none; it is the bridge's, and is reported here so a panel can say which model a
	// session starts on.
	agent                         *acpbridge.Bridge
	agentReason                   string
	agentCommand                  []string
	agentModels                   []string
	coordinatorRoles              []string
	agentCoordinatorNotifications string
	coordinatorStore              *delegation.Store
	coordinatorHandoff            *coordinatorHandoffHub
	agentBinding                  *agentBindingStore
	// agentTrace is the viewer's wire-log sink, nil when the project declared no
	// path or declared one this viewer refused; agentLogReason is the refusal's
	// sentence. Both are set before the server serves, so they are read without a
	// lock — the sink's own state is guarded inside it.
	agentTrace         *agentTraceSink
	agentLogReason     string
	delegationReadOnly bool
	// self is this binary's own path, which a configured command may name: a program is
	// looked for on PATH and then beside the viewer, exactly as the sdt companion is.
	self string
	// learn resolves the CLI used by the learning views and local QTI routes once.
	learn                learnRunner
	agentMu              sync.Mutex
	agentBrokerMu        sync.Mutex
	agentBrokerBootstrap func() error
	agentStreams         map[*agentStream]struct{}
	agentCurrent         string
	// agentHistoryNote reports whether the last activation restored the saved
	// main transcript or had to continue on a fresh provider session.
	agentHistoryNote string
}

// treeEntry is one corpus file in the /api/tree listing.
//
// Analysis/Plans/Plan are the resolved lifecycle edges (a plan's single parent
// analysis, an analysis' plans, a task file's plan), taken from the typed
// `analysis_id`/`plan_id` relations by internal/ctxrel — the one resolver the Go
// tools share. A `sources` citation never becomes an edge here: Sources is the
// human-readable derivation list, displayed as a reference list, and the
// frontmatter `links` list is generic correlation and is deliberately absent.
// Surfaces that display the raw lists read them from the /api/doc frontmatter.
type treeEntry struct {
	Path       string   `json:"path"`
	Kind       string   `json:"kind,omitempty"`
	Title      string   `json:"title,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Objective  string   `json:"objective,omitempty"`
	Status     string   `json:"status,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Analysis   string   `json:"analysis,omitempty"`
	Plans      []string `json:"plans,omitempty"`
	Plan       string   `json:"plan,omitempty"`
	Sources    []string `json:"sources,omitempty"`
	Created    string   `json:"created,omitempty"`
	Modified   string   `json:"modified,omitempty"`
	Image      string   `json:"image,omitempty"`
	Canvas     bool     `json:"canvas,omitempty"`
	Mermaid    bool     `json:"mermaid,omitempty"`
	IsMap      bool     `json:"isMap,omitempty"`
	MapID      string   `json:"mapId,omitempty"`
}

// docResponse is the .md payload of /api/doc.
type docResponse struct {
	Path        string `json:"path"`
	Frontmatter string `json:"frontmatter"`
	Markdown    string `json:"markdown"`
}

// canvasResponse is the .canvas payload of /api/doc (raw JSON Canvas content).
type canvasResponse struct {
	Path   string          `json:"path"`
	Canvas json.RawMessage `json:"canvas"`
}

// mermaidResponse is the .mmd payload of /api/doc (raw mermaid source).
type mermaidResponse struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}

// errResponse mirrors errorResponse in sdt CLI responses across the API root.
type errResponse struct {
	Error string `json:"error"`
}

// newHandler builds the viewer mux for the given root directory.
func newHandler(root string) (http.Handler, error) {
	s, err := newServer(root)
	if err != nil {
		return nil, err
	}
	return s.mux(), nil
}

// newServer stats the root and loads the in-memory caches. Semantic search is
// enabled from the root's .sdt.yaml (search.semantic/model), defaulting off.
func newServer(root string) (*server, error) {
	return newServerWith(root, semanticOptionsFromConfig(root), nil)
}

// newServerWith is newServer with explicit semantic options and optional flag
// overrides (precedence: override > options).
func newServerWith(root string, opts semanticOptions, overrides *semanticOverrides) (*server, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	if overrides != nil {
		overrides.apply(&opts)
	}
	s := &server{
		root:    root,
		corpus:  filepath.Join(root, corpus.ContextDir),
		broker:  newBroker(),
		semOpts: opts,
		// The bridge is created here, inert: it holds no socket and dials nothing
		// until the user activates it, so having it registered costs nothing.
		agent: acpbridge.New(acpbridge.Options{Root: root, Version: version}),
	}
	if h, ok := spaHandler(); ok {
		s.spa = h
	}
	if err := s.loadWiki(); err != nil {
		slog.Warn("sdtviewer: wiki graph unavailable", "err", err)
	}
	if err := s.loadSearch(); err != nil {
		slog.Warn("sdtviewer: search unavailable", "err", err)
	}
	return s, nil
}

// mux registers the API routes on the server.
func (s *server) mux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tree", s.handleTree)
	mux.HandleFunc("/api/todo", s.handleTodo)
	mux.HandleFunc("/api/doc", s.handleDoc)
	mux.HandleFunc("/api/file", s.handleFile)
	mux.HandleFunc("/api/search", s.handleSearch)
	mux.HandleFunc("/api/backlinks", s.handleBacklinks)
	mux.HandleFunc("/api/vocab", s.handleVocab)
	mux.HandleFunc("/api/semantic/graph", s.handleSemanticGraph)
	mux.HandleFunc("/api/semantic/status", s.handleSemanticStatus)
	mux.HandleFunc("/api/wiki/graph", s.handleWikiGraph)
	mux.HandleFunc("/api/wiki/rel", s.handleWikiRel)
	mux.HandleFunc("/api/wiki/board", s.handleWikiBoard)
	mux.HandleFunc("/api/events", s.handleEvents)
	mux.HandleFunc(agentStatePath, s.handleAgentState)
	mux.HandleFunc("/api/delegation/tasks", s.handleDelegationTasks)
	mux.HandleFunc("/api/delegation/messages", s.handleDelegationMessages)
	mux.HandleFunc("/api/delegation/trace", s.handleDelegationTrace)
	mux.HandleFunc(agentActivatePath, s.handleAgentActivate)
	mux.HandleFunc(agentDeactivatePath, s.handleAgentDeactivate)
	mux.HandleFunc(agentCommandPath, s.handleAgentCommand)
	mux.HandleFunc(agentStreamPath, s.handleAgentStream)
	mux.HandleFunc(agentNewChatPath, s.handleAgentNewChat)
	mux.HandleFunc(coordinatorStatePath, s.handleCoordinatorState)
	mux.HandleFunc(coordinatorMessagePath, s.handleCoordinatorMessage)
	mux.HandleFunc(coordinatorRetryPath, s.handleCoordinatorRetry)
	mux.HandleFunc(coordinatorDecisionPath, s.handleCoordinatorDecision)
	mux.HandleFunc(contextCommandPath, s.handleContextCommand)
	mux.HandleFunc(learnCoursePath, s.handleLearnCourse)
	mux.HandleFunc(learnLessonPath, s.handleLearnLesson)
	mux.HandleFunc(learnQTIPath, s.handleLearnQTI)
	mux.HandleFunc(learnRecordPath, s.handleLearnRecord)
	mux.HandleFunc("/", s.handleIndex)
	return mux
}

// handleIndex serves the embedded SPA (with hash-route fallback) when a build
// is embedded, else the placeholder page at / only.
func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if s.spa != nil {
		s.spa.ServeHTTP(w, r)
		return
	}
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(indexHTML)); err != nil {
		//nolint:errcheck -- best effort: client is gone
		_ = err
	}
}

// handleTree walks the corpus (root/context) excluding tmp/, scripts/ and
// the external capture area, returning .md (frontmatter title/summary/created) and .canvas files
// tagged with canvas. A missing corpus yields an empty listing.
func (s *server) handleTree(w http.ResponseWriter, _ *http.Request) {
	entries := s.treeEntries()
	if entries == nil {
		entries = []treeEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// applyResolvedEdges stamps the typed lifecycle edges onto the entries: a plan
// its single analysis, an analysis the plans that name it, a task file its plan.
// Non-markdown entries have no frontmatter and therefore no edge.
func applyResolvedEdges(entries []treeEntry, edges *ctxrel.Edges) {
	for i := range entries {
		ref := entries[i].Path
		switch entries[i].Kind {
		case "plan":
			entries[i].Analysis = edges.ParentOf(ref)
		case "analysis":
			entries[i].Plans = edges.ChildrenOf(ref)
		case "tasks":
			entries[i].Plan = edges.ParentOf(ref)
		}
	}
}

// handleDoc serves a validated corpus file: frontmatter+markdown for .md, raw
// JSON Canvas content for .canvas, raw mermaid source for .mmd.
// Missing/outside-corpus/unsupported = 404.
func (s *server) handleDoc(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	full, data, ok := s.readCorpusFile(w, rel)
	if !ok {
		return
	}
	switch filepath.Ext(full) {
	case markdownExt:
		fm, body := contextwiki.SplitFrontmatter(string(data))
		writeJSON(w, http.StatusOK, docResponse{Path: rel, Frontmatter: fm, Markdown: body})
	case canvasExt:
		writeJSON(w, http.StatusOK, canvasResponse{Path: rel, Canvas: json.RawMessage(data)})
	case mermaidExt:
		writeJSON(w, http.StatusOK, mermaidResponse{Path: rel, Source: string(data)})
	default:
		writeErr(w, http.StatusNotFound, "unsupported file type")
	}
}

// handleFile serves an allowlisted image from the corpus (used for frontmatter
// `image:` thumbnails and inline body images). Non-images, missing files and
// paths outside the corpus are opaque 404s.
func (s *server) handleFile(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	full, data, ok := s.readCorpusFile(w, rel)
	if !ok {
		return
	}
	contentType, ok := imageContentTypes[strings.ToLower(filepath.Ext(full))]
	if !ok {
		writeErr(w, http.StatusNotFound, errNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	w.WriteHeader(http.StatusOK)
	//#nosec G705 -- validated allowlisted image bytes, served with nosniff
	if _, err := w.Write(data); err != nil {
		slog.Error("sdtviewer: write image", "err", err)
	}
}

// safePath resolves a project-root-relative corpus path (context/...) under
// the corpus, rejecting absolute, parent-escaped and non-corpus paths with
// filepath.Rel. ok=false for any invalid input.
func (s *server) safePath(rel string) (string, bool) {
	if rel == "" {
		return "", false
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) {
		return "", false
	}
	slash := filepath.ToSlash(clean)
	if slash != corpus.ContextDir && !strings.HasPrefix(slash, corpus.ContextDir+"/") {
		return "", false
	}
	inner := strings.TrimPrefix(slash, corpus.ContextDir+"/")
	if inner == "" || inner == "." {
		return "", false
	}
	if corpus.ExcludedPath(slash) {
		return "", false
	}
	full := filepath.Join(s.corpus, filepath.FromSlash(inner))
	r, err := filepath.Rel(s.corpus, full)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", false
	}
	return full, true
}

// writeJSON writes v as JSON with the given status; a marshal error is
// non-recoverable and dumped to the client as an opaque 500.
func writeJSON(w http.ResponseWriter, status int, v any) {
	buf, err := json.Marshal(v)
	if err != nil {
		slog.Error("sdtviewer: json encode", "err", err)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusInternalServerError)
		if _, werr := w.Write([]byte(`{"error":"internal error"}`)); werr != nil {
			slog.Error("sdtviewer: json error write", "err", werr)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if _, err := w.Write(buf); err != nil {
		slog.Error("sdtviewer: json write", "err", err)
	}
}

// writeErr writes a JSON error with the baseline security headers. It is the
// only error writer: handlers never send a raw err.Error() to a client.
func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errResponse{Error: msg})
}

// readCorpusFile resolves a corpus-relative path and reads it, writing the
// 404/500 response itself. ok is false when a response was already written, so
// callers return immediately. A read failure is logged with the real error and
// answered as an opaque "internal error".
func (s *server) readCorpusFile(w http.ResponseWriter, rel string) (full string, data []byte, ok bool) {
	full, ok = s.safePath(rel)
	if !ok {
		writeErr(w, http.StatusNotFound, errNotFound)
		return "", nil, false
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		writeErr(w, http.StatusNotFound, errNotFound)
		return "", nil, false
	}
	data, err = os.ReadFile(full) //#nosec G304 -- path validated against corpus
	if err != nil {
		slog.Error("sdtviewer: read corpus file", "path", rel, "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return "", nil, false
	}
	return full, data, true
}
