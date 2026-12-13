package i18n

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/cookie"
	"go.laravel.com/head"
	"go.laravel.com/web"
)

// AcceptLanguageTag is one parsed entry from an HTTP Accept-Language header.
type AcceptLanguageTag struct {
	Tag     string
	Primary string
	Quality float32
}

// ParseAcceptLanguage parses an HTTP Accept-Language header sorted by descending q= weight,
// preserving header order on ties and discarding zero or invalid weights.
func ParseAcceptLanguage(header string) []AcceptLanguageTag {
	accepted, _, _ := parseAcceptLanguage(header)
	return accepted
}

func parseAcceptLanguage(header string) (accepted []AcceptLanguageTag, excluded []AcceptLanguageTag, excludeAll bool) {
	type indexedTag struct {
		idx int
		tag AcceptLanguageTag
	}
	parts := strings.Split(header, ",")
	indexed := make([]indexedTag, 0, len(parts))

	for idx, part := range parts {
		segments := strings.Split(strings.TrimSpace(part), ";")
		rawTag := strings.TrimSpace(segments[0])
		if rawTag == "" {
			continue
		}

		quality := float32(1.0)
		valid := true
		for _, param := range segments[1:] {
			k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
				continue
			}
			trimmedV := strings.TrimSpace(v)
			if !isValidHTTPQValue(trimmedV) {
				valid = false
				break
			}
			f64, err := strconv.ParseFloat(trimmedV, 32)
			if err != nil || math.IsNaN(f64) || math.IsInf(f64, 0) || f64 < 0.0 || f64 > 1.0 {
				valid = false
				break
			}
			quality = float32(f64)
		}
		if !valid {
			continue
		}

		if rawTag == "*" {
			if quality == 0.0 {
				excludeAll = true
			}
			continue
		}

		norm := NormalizeLocaleCode(rawTag)
		if norm == "" || !isValidLocaleTag(norm) {
			continue
		}
		primary, _, _ := strings.Cut(norm, "-")
		primary = strings.ToLower(primary)
		if primary == "" {
			continue
		}

		tag := AcceptLanguageTag{Tag: norm, Primary: primary, Quality: quality}
		if quality == 0.0 {
			excluded = append(excluded, tag)
			continue
		}
		indexed = append(indexed, indexedTag{
			idx: idx,
			tag: tag,
		})
	}

	slices.SortFunc(indexed, func(a, b indexedTag) int {
		if a.tag.Quality != b.tag.Quality {
			if b.tag.Quality > a.tag.Quality {
				return 1
			}
			return -1
		}
		if a.idx < b.idx {
			return -1
		}
		if a.idx > b.idx {
			return 1
		}
		return 0
	})

	accepted = make([]AcceptLanguageTag, len(indexed))
	for i, it := range indexed {
		accepted[i] = it.tag
	}
	return accepted, excluded, excludeAll
}

// isValidHTTPQValue validates RFC 9110 §12.4.2 qvalue syntax:
// qvalue = ( "0" [ "." 0*3DIGIT ] ) / ( "1" [ "." 0*3("0") ] )
func isValidHTTPQValue(s string) bool {
	if len(s) == 0 {
		return false
	}
	switch s[0] {
	case '0':
		if len(s) == 1 {
			return true
		}
		if s[1] != '.' || len(s) > 5 {
			return false
		}
		for i := 2; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	case '1':
		if len(s) == 1 {
			return true
		}
		if s[1] != '.' || len(s) > 5 {
			return false
		}
		for i := 2; i < len(s); i++ {
			if s[i] != '0' {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isValidLocaleTag(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-') {
			return false
		}
	}
	return len(s) > 0
}

// LocalePath is the result of splitting a URL pathname into locale prefix and canonical path.
type LocalePath struct {
	Locale string `json:"locale"`
	Path   string `json:"path"`
}

// HreflangLink represents one <link rel="alternate" hreflang="..." href="..."> entry.
type HreflangLink struct {
	Hreflang string `json:"hreflang"`
	Href     string `json:"href"`
}

// LocaleInfo describes a supported locale for switcher UIs / Inertia shared props.
type LocaleInfo struct {
	Code       string `json:"code"`
	NativeName string `json:"nativeName"`
	IsDefault  bool   `json:"isDefault"`
	RTL        bool   `json:"rtl"`
}

// LocaleProps is a ready-to-share Inertia/JSON payload describing active locale and options.
type LocaleProps struct {
	Locale           string         `json:"locale"`
	DefaultLocale    string         `json:"defaultLocale"`
	Dir              string         `json:"dir"`
	CookieName       string         `json:"cookieName"`
	CookieMaxAgeSecs int64          `json:"cookieMaxAgeSecs"`
	SupportedLocales []LocaleInfo   `json:"supportedLocales"`
	Messages         map[string]any `json:"messages,omitempty"`
}

// RedirectDecision represents the outcome of evaluating an SEO-safe locale redirect.
type RedirectDecision struct {
	ShouldRedirect bool
	Locale         string
	Location       string
	Status         int
	Vary           string
}

// Response converts a redirect decision into a 302 Found Laravel response with Vary header, or nil.
func (d RedirectDecision) Response() *web.Response {
	if !d.ShouldRedirect {
		return nil
	}
	status := d.Status
	if status == 0 {
		status = http.StatusFound
	}
	return web.Redirect(d.Location).
		WithStatus(status).
		WithHeader("Vary", d.Vary)
}

// Negotiator performs SEO-safe bot-aware locale negotiation, path prefix routing, hreflang
// generation, and locale cookie management.
type Negotiator struct {
	mu               sync.RWMutex
	redirectEnabled  bool
	defaultLocale    string
	supportedLocales []string
	localizablePaths []string
	cookieName       string
	cookieMaxAgeSecs int64
	cookieHTTPOnly   bool
	cookieSecure     bool
	countryHeader    string
	queryParam       string
	appURL           string
	countryMap       map[string]string
	languageAliases  map[string][]string
	extraBotTokens   []string
	customNames      map[string]string
}

// NewNegotiator constructs a Negotiator with an explicit defaultLocale and supportedLocales.
func NewNegotiator(defaultLocale string, supportedLocales []string) (*Negotiator, error) {
	defNorm := NormalizeLocaleCode(defaultLocale)
	if defNorm == "" {
		return nil, fmt.Errorf("%w: default_locale must not be empty", ErrInvalidConfig)
	}
	var list []string
	for _, raw := range supportedLocales {
		norm := NormalizeLocaleCode(raw)
		if norm == "" {
			continue
		}
		exists := false
		for _, ex := range list {
			if strings.EqualFold(ex, norm) {
				exists = true
				break
			}
		}
		if !exists {
			list = append(list, norm)
		}
	}
	hasDefault := false
	for _, l := range list {
		if strings.EqualFold(l, defNorm) {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		list = append([]string{defNorm}, list...)
	}

	return &Negotiator{
		redirectEnabled:  true,
		defaultLocale:    defNorm,
		supportedLocales: list,
		localizablePaths: []string{"/"},
		cookieName:       DefaultCookieName,
		cookieMaxAgeSecs: DefaultCookieMaxAgeSecs,
		countryHeader:    DefaultCountryHeader,
		queryParam:       DefaultQueryParam,
		countryMap:       DefaultCountryLocaleMap(),
		languageAliases:  DefaultLanguageAliases(),
		customNames:      make(map[string]string),
	}, nil
}

// GIFsDefault returns a Negotiator preloaded with the 40-locale catalog and country map.
func GIFsDefault() *Negotiator {
	n, _ := NewNegotiator(DefaultLocale, DefaultGIFsLocales)
	return n
}

// NegotiatorFromConfig constructs a Negotiator from Config.
func NegotiatorFromConfig(cfg *Config) *Negotiator {
	return &Negotiator{
		redirectEnabled:  cfg.RedirectEnabled,
		defaultLocale:    cfg.NormalizedDefaultLocale(),
		supportedLocales: cfg.ParsedSupportedLocales(),
		localizablePaths: cfg.ParsedLocalizablePaths(),
		cookieName:       cfg.NormalizedCookieName(),
		cookieMaxAgeSecs: cfg.ClampedMaxAgeSecs(),
		cookieHTTPOnly:   cfg.CookieHTTPOnly,
		cookieSecure:     cfg.CookieSecure,
		countryHeader:    cfg.NormalizedCountryHeader(),
		queryParam:       cfg.NormalizedQueryParam(),
		appURL:           cfg.AppURL,
		countryMap:       DefaultCountryLocaleMap(),
		languageAliases:  DefaultLanguageAliases(),
		extraBotTokens:   append([]string(nil), cfg.ExtraBotTokens...),
		customNames:      make(map[string]string),
	}
}

func (n *Negotiator) WithLocalizablePaths(paths ...string) *Negotiator {
	var clean []string
	for _, p := range paths {
		if t := strings.TrimSpace(p); t != "" {
			clean = append(clean, t)
		}
	}
	n.mu.Lock()
	n.localizablePaths = clean
	n.mu.Unlock()
	return n
}

func (n *Negotiator) WithExtraBotTokens(tokens ...string) *Negotiator {
	cp := append([]string(nil), tokens...)
	n.mu.Lock()
	n.extraBotTokens = cp
	n.mu.Unlock()
	return n
}

func (n *Negotiator) WithCountryMapping(countryISO2, locale string) *Negotiator {
	key := strings.ToUpper(strings.TrimSpace(countryISO2))
	val := NormalizeLocaleCode(locale)
	n.mu.Lock()
	n.countryMap[key] = val
	n.mu.Unlock()
	return n
}

func (n *Negotiator) WithLanguageAlias(fromTag string, targets ...string) *Negotiator {
	key := strings.ToLower(NormalizeLocaleCode(fromTag))
	vals := make([]string, 0, len(targets))
	for _, t := range targets {
		vals = append(vals, NormalizeLocaleCode(t))
	}
	n.mu.Lock()
	n.languageAliases[key] = vals
	n.mu.Unlock()
	return n
}

func (n *Negotiator) DefaultLocale() string      { return n.defaultLocale }
func (n *Negotiator) SupportedLocales() []string { return append([]string(nil), n.supportedLocales...) }
func (n *Negotiator) CookieName() string         { return n.cookieName }

// LocalizedLocales returns all non-default (URL-prefixed) locales.
func (n *Negotiator) LocalizedLocales() []string {
	var out []string
	for _, loc := range n.supportedLocales {
		if !strings.EqualFold(loc, n.defaultLocale) {
			out = append(out, loc)
		}
	}
	return out
}

// CanonicalLocale returns the canonical supported locale matching raw, if any.
func (n *Negotiator) CanonicalLocale(raw string) (string, bool) {
	norm := NormalizeLocaleCode(raw)
	if norm == "" {
		return "", false
	}
	for _, loc := range n.supportedLocales {
		if strings.EqualFold(loc, norm) {
			return loc, true
		}
	}
	return "", false
}

// IsSupported reports whether locale is supported.
func (n *Negotiator) IsSupported(locale string) bool {
	_, ok := n.CanonicalLocale(locale)
	return ok
}

// IsLocalizedLocale reports whether raw is a supported non-default locale.
func (n *Negotiator) IsLocalizedLocale(raw string) bool {
	c, ok := n.CanonicalLocale(raw)
	return ok && !strings.EqualFold(c, n.defaultLocale)
}

// IsBot reports whether userAgent identifies a crawler/bot.
func (n *Negotiator) IsBot(userAgent string) bool {
	n.mu.RLock()
	extra := n.extraBotTokens
	n.mu.RUnlock()
	return IsBotWithExtra(userAgent, extra)
}

// IsBotRequest reports whether r's User-Agent identifies a crawler/bot.
func (n *Negotiator) IsBotRequest(r *web.Request) bool {
	if r == nil {
		return false
	}
	return n.IsBot(r.Header.Get("User-Agent"))
}

// MatchAcceptLanguage matches the highest-weighted supported locale from Accept-Language using
// exact match, full-tag aliases, 2-part script prefix, primary subtag, and primary aliases.
func (n *Negotiator) MatchAcceptLanguage(header string) (string, bool) {
	if strings.TrimSpace(header) == "" {
		return "", false
	}
	accepted, excluded, _ := parseAcceptLanguage(header)
	return n.matchAcceptedTags(accepted, excluded)
}

func (n *Negotiator) matchAcceptedTags(accepted, excluded []AcceptLanguageTag) (string, bool) {
	for _, entry := range accepted {
		matched, exactMatch, ok := n.resolveTagWithSpecificity(entry.Tag, entry.Primary)
		if !ok {
			continue
		}
		if !exactMatch && n.isLocaleExcluded(matched, excluded) {
			continue
		}
		return matched, true
	}
	return "", false
}

func (n *Negotiator) isLocaleExcluded(candidate string, excluded []AcceptLanguageTag) bool {
	if len(excluded) == 0 {
		return false
	}
	candLower := strings.ToLower(NormalizeLocaleCode(candidate))
	for _, excl := range excluded {
		exclLower := strings.ToLower(excl.Tag)
		if candLower == exclLower || strings.HasPrefix(candLower, exclLower+"-") {
			return true
		}
		if targets, ok := n.lookupAlias(exclLower); ok {
			for _, target := range targets {
				if m, ok := n.CanonicalLocale(target); ok && strings.EqualFold(m, candidate) {
					return true
				}
			}
		}
	}
	return false
}

func (n *Negotiator) lookupAlias(key string) ([]string, bool) {
	n.mu.RLock()
	targets, ok := n.languageAliases[key]
	if ok {
		targets = append([]string(nil), targets...)
	}
	n.mu.RUnlock()
	return targets, ok
}

func (n *Negotiator) resolveTagWithSpecificity(normalizedTag, primary string) (matched string, exact bool, ok bool) {
	// 1. Exact BCP 47 match.
	if m, found := n.CanonicalLocale(normalizedTag); found {
		return m, true, true
	}
	// 2. Full-tag alias.
	if targets, found := n.lookupAlias(strings.ToLower(normalizedTag)); found {
		for _, target := range targets {
			if m, ok := n.CanonicalLocale(target); ok {
				return m, true, true
			}
		}
	}
	// 3. Language+script prefix for 3-part tags (e.g. zh-Hant-TW -> zh-Hant).
	parts := strings.Split(normalizedTag, "-")
	if len(parts) >= 2 {
		twoPart := parts[0] + "-" + parts[1]
		if m, found := n.CanonicalLocale(twoPart); found {
			return m, false, true
		}
		if targets, found := n.lookupAlias(strings.ToLower(twoPart)); found {
			for _, target := range targets {
				if m, ok := n.CanonicalLocale(target); ok {
					return m, false, true
				}
			}
		}
	}
	// 4. Primary language subtag direct match.
	if m, found := n.CanonicalLocale(primary); found {
		return m, false, true
	}
	// 5. Primary language subtag alias (no/nn -> nb, fil -> tl).
	if targets, found := n.lookupAlias(primary); found {
		for _, target := range targets {
			if m, ok := n.CanonicalLocale(target); ok {
				return m, false, true
			}
		}
	}
	return "", false, false
}

// MatchCountry maps an ISO 3166-1 alpha-2 country code to a supported locale, ignoring XX and T1.
func (n *Negotiator) MatchCountry(country string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(country))
	if len(code) != 2 || !isASCIIAlpha(code) || code == "XX" || code == "T1" {
		return "", false
	}
	n.mu.RLock()
	target, ok := n.countryMap[code]
	n.mu.RUnlock()
	if !ok {
		return "", false
	}
	return n.CanonicalLocale(target)
}

// DetectLocaleFromHeaders negotiates locale from Accept-Language first, falling back to country
// unless the country-derived locale was explicitly excluded (q=0) in Accept-Language.
func (n *Negotiator) DetectLocaleFromHeaders(acceptLanguage, country string) (string, bool) {
	var excluded []AcceptLanguageTag
	var excludeAll bool
	if strings.TrimSpace(acceptLanguage) != "" {
		var accepted []AcceptLanguageTag
		accepted, excluded, excludeAll = parseAcceptLanguage(acceptLanguage)
		if loc, ok := n.matchAcceptedTags(accepted, excluded); ok {
			return loc, true
		}
	}
	loc, ok := n.MatchCountry(country)
	if !ok {
		return "", false
	}
	if excludeAll || n.isLocaleExcluded(loc, excluded) {
		return "", false
	}
	return loc, true
}

// DetectLocale negotiates locale from r's Accept-Language and country header.
func (n *Negotiator) DetectLocale(r *web.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	return n.DetectLocaleFromHeaders(
		strings.Join(r.Header.Values("Accept-Language"), ","),
		r.Header.Get(n.countryHeader),
	)
}

// CookieLocale reads and validates the visitor's explicit locale override cookie.
func (n *Negotiator) CookieLocale(r *web.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	raw := r.CookieValue(n.cookieName)
	if raw == "" {
		return "", false
	}
	return n.CanonicalLocale(raw)
}

// QueryLocale reads and validates an explicit locale query parameter (e.g. ?lang=de).
func (n *Negotiator) QueryLocale(r *web.Request) (string, bool) {
	if r == nil || n.queryParam == "" || r.URL == nil {
		return "", false
	}
	raw := r.URL.Query().Get(n.queryParam)
	if raw == "" {
		return "", false
	}
	return n.CanonicalLocale(raw)
}

// ResolveRequestLocale resolves the active locale for r with strict precedence:
//  1. Explicit non-default locale prefix in URL path (/de/tools -> "de").
//  2. Explicit supported query parameter (?lang=fr) if enabled.
//  3. Explicit preference cookie override (site_locale).
//  4. Crawlers/bots stay on defaultLocale (never redirected or mutated by Accept-Language/geo).
//  5. Header negotiation (Accept-Language -> CF-IPCountry).
//  6. Fallback to defaultLocale.
func (n *Negotiator) ResolveRequestLocale(r *web.Request) string {
	if r == nil || r.URL == nil {
		return n.defaultLocale
	}
	split := n.SplitLocalePath(r.URL.Path)
	if !strings.EqualFold(split.Locale, n.defaultLocale) {
		if c, ok := n.CanonicalLocale(split.Locale); ok {
			return c
		}
	}
	if qLoc, ok := n.QueryLocale(r); ok {
		return qLoc
	}
	if cLoc, ok := n.CookieLocale(r); ok {
		return cLoc
	}
	if n.IsBotRequest(r) {
		return n.defaultLocale
	}
	if detected, ok := n.DetectLocale(r); ok {
		return detected
	}
	return n.defaultLocale
}

// HasLocalizedEquivalent reports whether pathname matches a configured localizable path pattern.
func (n *Negotiator) HasLocalizedEquivalent(pathname string) bool {
	norm := normalizePathname(pathname)
	n.mu.RLock()
	paths := n.localizablePaths
	n.mu.RUnlock()
	for _, pat := range paths {
		p := strings.TrimSpace(pat)
		if p == "*" || p == "/*" {
			return true
		}
		if prefix, ok := strings.CutSuffix(p, "/*"); ok {
			normPrefix := normalizePathname(prefix)
			if norm == normPrefix || strings.HasPrefix(norm, normPrefix+"/") {
				return true
			}
		} else if prefix, ok := strings.CutSuffix(p, "*"); ok {
			if strings.HasPrefix(norm, normalizePathname(prefix)) {
				return true
			}
		} else if norm == normalizePathname(p) {
			return true
		}
	}
	return false
}

// LocalizedPath formats the canonical URL path for locale and unprefixed path.
func (n *Negotiator) LocalizedPath(locale, path string) string {
	canonical, ok := n.CanonicalLocale(locale)
	if !ok {
		canonical = n.defaultLocale
	}
	normPath := normalizePathname(path)
	if strings.EqualFold(canonical, n.defaultLocale) {
		return normPath
	}
	if normPath == "/" {
		return "/" + canonical
	}
	return "/" + canonical + normPath
}

// SplitLocalePath splits "/de/tools" into {Locale:"de", Path:"/tools"}, "/ja" into {Locale:"ja", Path:"/"}.
func (n *Negotiator) SplitLocalePath(pathname string) LocalePath {
	norm := normalizePathname(pathname)
	trimmed := strings.TrimLeft(norm, "/")
	if trimmed == "" {
		return LocalePath{Locale: n.defaultLocale, Path: "/"}
	}
	first, rest, _ := strings.Cut(trimmed, "/")
	if canonical, ok := n.CanonicalLocale(first); ok && !strings.EqualFold(canonical, n.defaultLocale) {
		inner := "/"
		if rest != "" {
			inner = normalizePathname("/" + rest)
		}
		return LocalePath{Locale: canonical, Path: inner}
	}
	return LocalePath{Locale: n.defaultLocale, Path: norm}
}

// SwitchTarget computes where a language switcher navigating to targetLocale should land.
func (n *Negotiator) SwitchTarget(pathname, rawQuery, targetLocale string) (string, error) {
	canonical, ok := n.CanonicalLocale(targetLocale)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedLocale, targetLocale)
	}
	split := n.SplitLocalePath(pathname)
	var dest string
	if n.HasLocalizedEquivalent(split.Path) {
		dest = n.LocalizedPath(canonical, split.Path)
	} else {
		dest = normalizePathname(pathname)
	}
	query := rewriteLocaleQuery(rawQuery, n.queryParam, canonical)
	return formatRedirectURI(dest, query), nil
}

// RedirectDecision evaluates whether r should receive an SEO-safe 302 locale redirect.
// Never redirects bots, non-GET/HEAD requests, already-localized URLs, non-localizable paths,
// visitors with a valid locale cookie or explicit query override, or visitors matching defaultLocale.
func (n *Negotiator) RedirectDecision(r *web.Request) RedirectDecision {
	if !n.redirectEnabled || r == nil || r.URL == nil {
		return RedirectDecision{}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return RedirectDecision{}
	}
	split := n.SplitLocalePath(r.URL.Path)
	if !strings.EqualFold(split.Locale, n.defaultLocale) {
		return RedirectDecision{}
	}
	pathname := split.Path
	if !n.HasLocalizedEquivalent(pathname) {
		return RedirectDecision{}
	}
	if n.IsBotRequest(r) {
		return RedirectDecision{}
	}
	if _, ok := n.CookieLocale(r); ok {
		return RedirectDecision{}
	}
	if _, ok := n.QueryLocale(r); ok {
		return RedirectDecision{}
	}
	detected, ok := n.DetectLocale(r)
	if !ok || strings.EqualFold(detected, n.defaultLocale) {
		return RedirectDecision{}
	}
	escapedPath := normalizePathname(r.URL.EscapedPath())
	var target string
	if escapedPath == "/" {
		target = "/" + detected
	} else {
		target = "/" + detected + escapedPath
	}
	loc := appendQuery(target, r.URL.RawQuery)
	return RedirectDecision{
		ShouldRedirect: true,
		Locale:         detected,
		Location:       loc,
		Status:         http.StatusFound,
		Vary:           LocaleVaryHeader,
	}
}

// BuildLocaleCookie builds the client-readable preference cookie for locale.
func (n *Negotiator) BuildLocaleCookie(locale string) (*http.Cookie, error) {
	canonical, ok := n.CanonicalLocale(locale)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedLocale, locale)
	}
	secure := n.cookieSecure || strings.HasPrefix(strings.ToLower(strings.TrimSpace(n.appURL)), "https://")
	c := cookie.New(n.cookieName, canonical, time.Duration(n.cookieMaxAgeSecs)*time.Second)
	c.Path = "/"
	c.SameSite = http.SameSiteLaxMode
	c.HttpOnly = n.cookieHTTPOnly
	c.Secure = secure
	return c, nil
}

// RemovalCookie builds an expired cookie clearing the explicit locale preference.
func (n *Negotiator) RemovalCookie() *http.Cookie {
	secure := n.cookieSecure ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(n.appURL)), "https://") ||
		strings.HasPrefix(n.cookieName, "__Secure-") ||
		strings.HasPrefix(n.cookieName, "__Host-")
	c := cookie.Forget(n.cookieName)
	c.Path = "/"
	c.SameSite = http.SameSiteLaxMode
	c.HttpOnly = n.cookieHTTPOnly
	c.Secure = secure
	return c
}

// HreflangLinks generates alternate links for every supported locale plus x-default.
func (n *Negotiator) HreflangLinks(canonicalPath, baseURL string) []HreflangLink {
	origin := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	defaultPath := formatRedirectURI(n.LocalizedPath(n.defaultLocale, canonicalPath), "")
	links := make([]HreflangLink, 0, len(n.supportedLocales)+1)

	for _, loc := range n.supportedLocales {
		locPath := formatRedirectURI(n.LocalizedPath(loc, canonicalPath), "")
		href := locPath
		if origin != "" {
			href = origin + locPath
		}
		links = append(links, HreflangLink{Hreflang: loc, Href: href})
	}
	xDefault := defaultPath
	if origin != "" {
		xDefault = origin + defaultPath
	}
	links = append(links, HreflangLink{Hreflang: "x-default", Href: xDefault})
	return links
}

// HeadLinks converts HreflangLinks into go.laravel.com/head.Link entries.
func (n *Negotiator) HeadLinks(canonicalPath, baseURL string) []head.Link {
	alts := n.HreflangLinks(canonicalPath, baseURL)
	links := make([]head.Link, len(alts))
	for i, a := range alts {
		links[i] = head.Link{
			Rel:      "alternate",
			Hreflang: a.Hreflang,
			Href:     a.Href,
		}
	}
	return links
}

// ApplyHreflangHead merges hreflang <link rel="alternate"> tags into Laravel's request head metadata.
func (n *Negotiator) ApplyHreflangHead(ctx context.Context, canonicalPath, baseURL string) {
	head.Merge(ctx, head.Head{Links: n.HeadLinks(canonicalPath, baseURL)})
}

// InertiaProps builds a LocaleProps payload ready for Inertia / JSON hydration.
func (n *Negotiator) InertiaProps(activeLocale string, messages map[string]any) LocaleProps {
	resolved, ok := n.CanonicalLocale(activeLocale)
	if !ok {
		resolved = n.defaultLocale
	}
	infos := make([]LocaleInfo, len(n.supportedLocales))
	for i, code := range n.supportedLocales {
		native := code
		if custom, ok := n.customNames[code]; ok {
			native = custom
		} else if builtIn, ok := NativeLocaleName(code); ok {
			native = builtIn
		}
		infos[i] = LocaleInfo{
			Code:       code,
			NativeName: native,
			IsDefault:  strings.EqualFold(code, n.defaultLocale),
			RTL:        IsRTLLocale(code),
		}
	}
	dir := "ltr"
	if IsRTLLocale(resolved) {
		dir = "rtl"
	}
	return LocaleProps{
		Locale:           resolved,
		DefaultLocale:    n.defaultLocale,
		Dir:              dir,
		CookieName:       n.cookieName,
		CookieMaxAgeSecs: n.cookieMaxAgeSecs,
		SupportedLocales: infos,
		Messages:         messages,
	}
}

// AllLocalizedPaths expands canonicalPaths across every non-default locale (handy for sitemaps).
func (n *Negotiator) AllLocalizedPaths(canonicalPaths []string) []string {
	localized := n.LocalizedLocales()
	out := make([]string, 0, len(localized)*len(canonicalPaths))
	for _, loc := range localized {
		for _, p := range canonicalPaths {
			out = append(out, n.LocalizedPath(loc, p))
		}
	}
	return out
}

func normalizePathname(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "/" {
		return "/"
	}
	trimmed = "/" + strings.TrimLeft(trimmed, "/\\")
	stripped := strings.TrimRight(trimmed, "/")
	if stripped == "" {
		return "/"
	}
	return stripped
}

func formatRedirectURI(targetPath, rawQuery string) string {
	escapedPath := (&url.URL{Path: targetPath}).EscapedPath()
	return appendQuery(escapedPath, rawQuery)
}

func rewriteLocaleQuery(rawQuery, queryParam, canonicalLocale string) string {
	q := strings.TrimPrefix(strings.TrimSpace(rawQuery), "?")
	if q == "" || queryParam == "" {
		return q
	}
	vals, err := url.ParseQuery(q)
	if err != nil || !vals.Has(queryParam) {
		return q
	}
	vals.Set(queryParam, canonicalLocale)
	return vals.Encode()
}

func appendQuery(path, rawQuery string) string {
	q := strings.TrimPrefix(strings.TrimSpace(rawQuery), "?")
	if q == "" {
		return path
	}
	return path + "?" + q
}
