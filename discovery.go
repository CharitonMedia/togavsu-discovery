// Package discovery is the Discovery module for Togavsu: written discovery on a matter,
// starting from a document already on the matter (requests received or answers received),
// client answers, firm review, privilege, exhibits, production sets and opposing-answer
// analysis.
//
// The module runs in its own container. It reaches core records only through the core
// API with its scoped token and the viewer's context token, so roles and
// attorney-only rules come from the core. It keeps its own rows in its own schema
// (mod_discovery) through its own database login, and never keeps file bytes: every
// source document, upload, export and stamped exhibit is a core file.
package discovery

import (
	"context"
	"database/sql"
	"embed"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/CharitonMedia/togavsu-discovery/internal/modkit"
)

// ID is the module id from the manifest.
const ID = "discovery"

// Version is the module version from the manifest.
const Version = "1.0.7"

// Prefix is where the core serves the module's pages and, for browsers, its
// endpoints (PRD 9.4). The OpenAPI document (routes.go openapi) lists
// module-relative paths instead: the core builds each agent tool's call target
// as "/m/" + module id + the listed path, so a prefixed path there would send
// every agent call to /m/discovery/m/discovery/..., which 404s.
const Prefix = "/m/" + ID

//go:embed package
var packageFS embed.FS

//go:embed pages
var pagesFS embed.FS

// Files returns the package files (manifest and migrations) by package path.
func Files() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(packageFS, "package", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := packageFS.ReadFile(p)
		if err != nil {
			return err
		}
		out[strings.TrimPrefix(p, "package/")] = b
		return nil
	})
	return out, err
}

// Config is what the container gets: the core's address, its secrets and its own DB.
type Config struct {
	Core          string
	Token         string
	WebhookSecret string
	DB            *sql.DB
	HTTP          *http.Client
	Now           func() time.Time
	// Log receives the module's log lines. It never gets a typed token value.
	Log *log.Logger
	// ProcessSync runs background processing in the request when true (tests).
	ProcessSync bool
	// AICall, when set, replaces the core createAiCall (unit tests).
	AICall func(ctx context.Context, tok, task, matterID string, input map[string]any) (string, error)
	// EventHandler, when set, replaces actOnEvent (unit tests).
	EventHandler func(ctx context.Context, ev modkit.EventPayload) error
	// TemplateText is a test-only seam for firm library templates when no core is wired.
	// kind is response, motion or letter.
	TemplateText func(kind string) (string, error)
}

// Server is the module's HTTP server.
type Server struct {
	c            Config
	eventWake    chan struct{}
	workerCancel context.CancelFunc
}

// New returns the server.
func New(c Config) *Server {
	if c.HTTP == nil {
		c.HTTP = http.DefaultClient
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = log.New(io.Discard, "", zero)
	}
	s := &Server{c: c}
	if c.DB != nil {
		s.ensureSeed(context.Background())
		s.startEventWorker()
		s.startReminderTicker() // slice L: the hourly reminder check
	}
	return s
}

// Handler serves every page, JSON endpoint and the event webhook.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	for _, rt := range s.routes() {
		m.HandleFunc(rt.Method+" "+rt.Path, rt.handler)
	}
	m.HandleFunc("POST /layout/{action}", s.layoutForms())
	m.HandleFunc("POST /events", s.events)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	m.HandleFunc("GET /static/{name}", s.static)
	return m
}

func (s *Server) now() time.Time { return s.c.Now().UTC() }

func (s *Server) logf(format string, args ...any) {
	if s.c.Log != nil {
		s.c.Log.Printf(format, args...)
	}
}
