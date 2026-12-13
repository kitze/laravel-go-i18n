// Package i18n provides SEO-safe bot-aware locale negotiation (URL prefix, query, cookie,
// Accept-Language, CF-IPCountry, and crawler User-Agent detection), JSON message catalogs with
// fallback & interpolation, hreflang link generation, and Laravel middleware.
package i18n

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	laravel "go.laravel.com"
	"go.laravel.com/web"
)

type localeCtxKey struct{}

// LocaleState is the per-request locale metadata attached to r.Context() by Middleware.
type LocaleState struct {
	Locale    string `json:"locale"`
	Path      string `json:"path"`
	Direction string `json:"direction"`
	IsBot     bool   `json:"isBot"`
}

// WithLocale attaches a LocaleState to ctx.
func WithLocale(ctx context.Context, state LocaleState) context.Context {
	return context.WithValue(ctx, localeCtxKey{}, state)
}

// StateFromContext returns the LocaleState attached to ctx by Middleware.
func StateFromContext(ctx context.Context) (LocaleState, bool) {
	st, ok := ctx.Value(localeCtxKey{}).(LocaleState)
	return st, ok
}

// LocaleFromContext returns the active locale stored in ctx, falling back to DefaultLocale.
func LocaleFromContext(ctx context.Context) string {
	if st, ok := StateFromContext(ctx); ok && st.Locale != "" {
		return st.Locale
	}
	return DefaultLocale
}

// I18n is the Laravel package & service exposing LocaleNegotiator and MessageCatalog.
type I18n struct {
	configure []func(*Config)

	mu         sync.RWMutex
	cfg        Config
	negotiator *Negotiator
	catalog    *MessageCatalog
}

// New creates a new i18n Laravel package.
func New(configure ...func(*Config)) *I18n {
	return &I18n{configure: configure}
}

// NewService constructs a standalone I18n service without booting a Laravel application.
func NewService(cfg Config) (*I18n, error) {
	svc := &I18n{}
	if err := svc.init(cfg); err != nil {
		return nil, err
	}
	return svc, nil
}

// Register installs I18n into a Laravel application and appends Middleware to the web group
// when RegisterMiddleware is enabled.
func (i *I18n) Register(app *laravel.Registrar) error {
	env := app.Env()
	appCfg := app.Config()

	cfg := DefaultConfig()
	cfg.RedirectEnabled = env.Bool("I18N_REDIRECT_ENABLED", true)
	cfg.DefaultLocale = env.String("I18N_DEFAULT_LOCALE", DefaultLocale)
	cfg.SupportedLocales = env.String("I18N_SUPPORTED_LOCALES", "")
	cfg.LocalizablePaths = env.String("I18N_LOCALIZABLE_PATHS", "/")
	cfg.CookieName = env.String("I18N_COOKIE_NAME", DefaultCookieName)
	cfg.CookieMaxAgeSecs = int64(env.Int("I18N_COOKIE_MAX_AGE_SECS", DefaultCookieMaxAgeSecs))
	cfg.CookieHTTPOnly = env.Bool("I18N_COOKIE_HTTP_ONLY", false)
	cfg.CookieSecure = env.Bool("I18N_COOKIE_SECURE", false)
	cfg.CountryHeader = env.String("I18N_COUNTRY_HEADER", DefaultCountryHeader)
	cfg.QueryParam = env.String("I18N_QUERY_PARAM", DefaultQueryParam)
	cfg.MessagesDir = env.String("I18N_MESSAGES_DIR", "")
	cfg.AppURL = appCfg.App.URL

	for _, fn := range i.configure {
		if fn != nil {
			fn(&cfg)
		}
	}

	if err := i.init(cfg); err != nil {
		return err
	}

	app.Services(i)

	if cfg.RegisterMiddleware {
		app.Middleware(func(m *laravel.Middleware) {
			m.Web.Append(Middleware{Service: i})
		})
	}
	return nil
}

// From returns the I18n service installed in ctx's Laravel application.
func From(ctx context.Context) *I18n {
	return laravel.ServicesOf[*I18n](ctx)
}

func (i *I18n) init(cfg Config) error {
	neg := NegotiatorFromConfig(&cfg)
	defLoc := cfg.NormalizedDefaultLocale()

	var cat *MessageCatalog
	var err error
	if dir := strings.TrimSpace(cfg.MessagesDir); dir != "" {
		cat, err = CatalogFromDir(dir, defLoc)
		if err != nil {
			return err
		}
	} else if cfg.MessagesFS != nil {
		cat, err = CatalogFromFS(cfg.MessagesFS, defLoc)
		if err != nil {
			return err
		}
	} else {
		cat = NewCatalog(defLoc)
	}

	keys, err := validateUniqueLocaleKeys(cfg.Messages)
	if err != nil {
		return err
	}
	for _, loc := range keys {
		if err := cat.InsertJSON(loc, cfg.Messages[loc]); err != nil {
			return err
		}
	}

	i.mu.Lock()
	i.cfg = cloneConfig(cfg)
	i.negotiator = neg
	i.catalog = cat
	i.mu.Unlock()
	return nil
}

func cloneConfig(cfg Config) Config {
	cfg.Messages = maps.Clone(cfg.Messages)
	cfg.ExtraBotTokens = slices.Clone(cfg.ExtraBotTokens)
	return cfg
}

func (i *I18n) Config() Config {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return cloneConfig(i.cfg)
}

func (i *I18n) Negotiator() *Negotiator {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.negotiator
}

func (i *I18n) Catalog() *MessageCatalog {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.catalog
}

// T translates key for locale with optional named Params.
func (i *I18n) T(locale, key string, params ...Param) string {
	return i.Catalog().T(locale, key, params...)
}

// TryT translates key for locale, returning ("", false) when absent across all fallbacks.
func (i *I18n) TryT(locale, key string, params ...Param) (string, bool) {
	return i.Catalog().TryT(locale, key, params...)
}

// Middleware performs SEO-safe bot-aware locale negotiation & optional 302 redirects on web routes,
// attaches LocaleState to r.Context(), and sets Content-Language on responses.
type Middleware struct {
	Service *I18n
	// SkipRedirect disables automatic 302 redirects on this middleware instance while still populating context.
	SkipRedirect bool
}

// Handle implements web.Middleware.
func (m Middleware) Handle(r *web.Request, next web.Next) *web.Response {
	svc := m.Service
	if svc == nil {
		svc = From(r)
	}
	neg := svc.Negotiator()

	if !m.SkipRedirect {
		if redir := neg.RedirectDecision(r).Response(); redir != nil {
			return redir
		}
	}

	activeLocale := neg.ResolveRequestLocale(r)
	var reqPath string
	if r.URL != nil {
		reqPath = r.URL.Path
	}
	split := neg.SplitLocalePath(reqPath)
	dir := "ltr"
	if IsRTLLocale(activeLocale) {
		dir = "rtl"
	}

	ctx := WithLocale(r.Context(), LocaleState{
		Locale:    activeLocale,
		Path:      split.Path,
		Direction: dir,
		IsBot:     neg.IsBotRequest(r),
	})

	res := next(r.WithContext(ctx))
	if res != nil && res.Header != nil {
		if res.Header.Get("Content-Language") == "" {
			res.Header.Set("Content-Language", activeLocale)
		}
		if strings.EqualFold(split.Locale, neg.DefaultLocale()) &&
			!strings.Contains(strings.ToLower(strings.Join(res.Header.Values("Vary"), ",")), "accept-language") {
			res.Header.Add("Vary", LocaleVaryHeader)
		}
	}
	return res
}
