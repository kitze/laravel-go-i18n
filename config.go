package i18n

import (
	"io/fs"
	"strings"
)

// Config configures the i18n locale negotiator, message catalog, and middleware.
type Config struct {
	// RedirectEnabled toggles SEO-safe automatic 302 locale redirects (default true).
	RedirectEnabled bool

	// DefaultLocale is the canonical unprefixed default locale (default "en").
	DefaultLocale string

	// SupportedLocales is a comma-separated list of supported BCP 47 locales.
	// Empty defaults to DefaultGIFsLocales (40 locales).
	SupportedLocales string

	// LocalizablePaths is a comma-separated list of exact paths or trailing-* prefixes
	// that have localized equivalents (e.g. "/,/tools,/tools/*"). Empty defaults to "/".
	LocalizablePaths string

	// CookieName is the explicit preference cookie name (default "site_locale").
	CookieName string

	// CookieMaxAgeSecs is the cookie lifetime in seconds (clamped 60..10y, default 1 year).
	CookieMaxAgeSecs int64

	// CookieHTTPOnly controls HttpOnly on the locale cookie (false by default for JS switchers).
	CookieHTTPOnly bool

	// CookieSecure explicitly forces Secure on the locale cookie (false auto-detects from APP_URL).
	CookieSecure bool

	// CountryHeader is the geo-IP country header (default "cf-ipcountry").
	CountryHeader string

	// QueryParam is an optional query parameter for explicit locale override (default "lang"; set "-" to disable).
	QueryParam string

	// MessagesDir optionally loads <locale>.json files from a filesystem directory at startup.
	MessagesDir string

	// MessagesFS optionally loads <locale>.json files from an embedded fs.FS at startup.
	MessagesFS fs.FS

	// Messages optionally seeds inline JSON strings keyed by locale code.
	Messages map[string]string

	// ExtraBotTokens appends additional case-insensitive crawler User-Agent substrings.
	ExtraBotTokens []string

	// RegisterMiddleware attaches Middleware to Laravel's web middleware group (default true).
	RegisterMiddleware bool

	// AppURL is used to infer Secure cookies when CookieSecure is false.
	AppURL string
}

// DefaultConfig returns production defaults matching laravel-rust-i18n.
func DefaultConfig() Config {
	return Config{
		RedirectEnabled:    true,
		DefaultLocale:      DefaultLocale,
		LocalizablePaths:   "/",
		CookieName:         DefaultCookieName,
		CookieMaxAgeSecs:   DefaultCookieMaxAgeSecs,
		CookieHTTPOnly:     false,
		CookieSecure:       false,
		CountryHeader:      DefaultCountryHeader,
		QueryParam:         DefaultQueryParam,
		RegisterMiddleware: true,
	}
}

func (c *Config) NormalizedDefaultLocale() string {
	norm := NormalizeLocaleCode(c.DefaultLocale)
	if norm == "" {
		return DefaultLocale
	}
	return norm
}

func (c *Config) ParsedSupportedLocales() []string {
	defaultLoc := c.NormalizedDefaultLocale()
	var list []string
	for _, raw := range strings.Split(c.SupportedLocales, ",") {
		if norm := NormalizeLocaleCode(raw); norm != "" {
			list = append(list, norm)
		}
	}
	if len(list) == 0 {
		list = append(list, DefaultGIFsLocales...)
	}

	hasDefault := false
	for _, loc := range list {
		if strings.EqualFold(loc, defaultLoc) {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		list = append([]string{defaultLoc}, list...)
	}

	deduped := make([]string, 0, len(list))
	for _, loc := range list {
		exists := false
		for _, ex := range deduped {
			if strings.EqualFold(ex, loc) {
				exists = true
				break
			}
		}
		if !exists {
			deduped = append(deduped, loc)
		}
	}
	return deduped
}

func (c *Config) ParsedLocalizablePaths() []string {
	var paths []string
	for _, raw := range strings.Split(c.LocalizablePaths, ",") {
		if p := strings.TrimSpace(raw); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return []string{"/"}
	}
	return paths
}

func (c *Config) NormalizedCookieName() string {
	trimmed := strings.TrimSpace(c.CookieName)
	if trimmed == "" || len(trimmed) > 64 {
		return DefaultCookieName
	}
	for i := 0; i < len(trimmed); i++ {
		b := trimmed[i]
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-') {
			return DefaultCookieName
		}
	}
	return trimmed
}

func (c *Config) NormalizedCountryHeader() string {
	trimmed := strings.TrimSpace(c.CountryHeader)
	if trimmed == "" {
		return DefaultCountryHeader
	}
	return trimmed
}

func (c *Config) NormalizedQueryParam() string {
	trimmed := strings.TrimSpace(c.QueryParam)
	if trimmed == "-" {
		return ""
	}
	if trimmed == "" {
		return DefaultQueryParam
	}
	return trimmed
}

func (c *Config) ClampedMaxAgeSecs() int64 {
	const minSecs = 60
	const maxSecs = 10 * 365 * 86_400
	if c.CookieMaxAgeSecs < minSecs {
		return minSecs
	}
	if c.CookieMaxAgeSecs > maxSecs {
		return maxSecs
	}
	return c.CookieMaxAgeSecs
}
