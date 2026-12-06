package i18n_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/kitze/laravel-go-i18n"
)

func newTestApp(t testing.TB, envVars map[string]string, opts laravel.Options) *laravel.App {
	t.Helper()
	vars := map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              crypt.GenerateKey(crypt.AES256CBC),
		"APP_URL":              "https://gifs.so",
		"CACHE_STORE":          "memory",
		"SESSION_DRIVER":       "memory",
		"QUEUE_CONNECTION":     "sync",
		"OTEL_SDK_DISABLED":    "true",
		"BROADCAST_CONNECTION": "discard",
		"FEATURE_STORE":        "memory",
		"MAIL_MAILER":          "log",
	}
	for k, v := range envVars {
		vars[k] = v
	}
	env := config.NewEnv(vars)
	opts.Env = env
	opts.Config = config.FromEnv(env)
	app, err := laravel.New(opts)
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func TestBotDetectionAcceptLanguageAliasesAndHreflang(t *testing.T) {
	t.Parallel()

	// Bot detection covers search, social, AI, CLI crawlers, never standard browsers.
	for _, botUA := range []string{
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
		"Twitterbot/1.0",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; ClaudeBot/1.0)",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.0",
		"curl/8.7.1",
		"HeadlessChrome/124.0.0.0",
	} {
		if !i18n.IsBot(botUA) {
			t.Errorf("expected IsBot=true for %q", botUA)
		}
	}
	for _, browserUA := range []string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:132.0) Gecko/20100101 Firefox/132.0",
	} {
		if i18n.IsBot(browserUA) {
			t.Errorf("expected IsBot=false for browser %q", browserUA)
		}
	}

	neg := i18n.GIFsDefault()
	// Accept-Language q-ordering + macrolanguage aliases (no-NO -> nb, fil-PH -> tl, zh-TW -> zh).
	if got, ok := neg.MatchAcceptLanguage("fr;q=0.5, de-AT;q=0.9, en;q=0.1"); !ok || got != "de" {
		t.Fatalf("MatchAcceptLanguage q-sort got (%q, %v), want de", got, ok)
	}
	if got, ok := neg.MatchAcceptLanguage("no-NO,no;q=0.9"); !ok || got != "nb" {
		t.Fatalf("no-NO alias got (%q, %v), want nb", got, ok)
	}
	if got, ok := neg.MatchAcceptLanguage("fil-PH"); !ok || got != "tl" {
		t.Fatalf("fil-PH alias got (%q, %v), want tl", got, ok)
	}
	if got, ok := neg.MatchAcceptLanguage("zh-Hant-TW"); !ok || got != "zh" {
		t.Fatalf("zh-Hant-TW fallback got (%q, %v), want zh", got, ok)
	}
	// Country fallback ignores XX and T1; explicit English Accept-Language wins over DE country!
	if _, ok := neg.MatchCountry("XX"); ok {
		t.Fatal("XX must not match country")
	}
	if got, ok := neg.DetectLocaleFromHeaders("en-US,en;q=0.9", "DE"); !ok || got != "en" {
		t.Fatalf("Accept-Language en must beat CF-IPCountry DE, got (%q, %v)", got, ok)
	}
	if got, ok := neg.DetectLocaleFromHeaders("", "JP"); !ok || got != "ja" {
		t.Fatalf("CF-IPCountry JP got (%q, %v), want ja", got, ok)
	}

	// hreflang links include all supported locales + x-default pointing to unprefixed default path.
	smallNeg, err := i18n.NewNegotiator("en", []string{"en", "de", "ja"})
	if err != nil {
		t.Fatalf("NewNegotiator: %v", err)
	}
	links := smallNeg.HreflangLinks("/tools/compress", "https://gifs.so")
	if len(links) != 4 {
		t.Fatalf("expected 4 hreflang links, got %d: %+v", len(links), links)
	}
	if links[0].Hreflang != "en" || links[0].Href != "https://gifs.so/tools/compress" ||
		links[1].Hreflang != "de" || links[1].Href != "https://gifs.so/de/tools/compress" ||
		links[3].Hreflang != "x-default" || links[3].Href != "https://gifs.so/tools/compress" {
		t.Fatalf("unexpected hreflang links: %+v", links)
	}

	// SwitchTarget preserves query and stays put on non-localizable paths.
	smallNeg.WithLocalizablePaths("/", "/tools/*")
	if dest, err := smallNeg.SwitchTarget("/de/tools/gif", "sort=hot", "ja"); err != nil || dest != "/ja/tools/gif?sort=hot" {
		t.Fatalf("SwitchTarget got (%q, %v)", dest, err)
	}
	if dest, err := smallNeg.SwitchTarget("/app/billing", "tab=1", "de"); err != nil || dest != "/app/billing?tab=1" {
		t.Fatalf("non-localizable SwitchTarget got (%q, %v)", dest, err)
	}
}

func TestMessageCatalogFallbackInterpolationAndSymlinkRejection(t *testing.T) {
	t.Parallel()

	cat, err := i18n.CatalogFromMap("en", map[string]string{
		"en": `{"Home":{"greeting":"Hello, {name}!","items":"You have :count items (:count_max max)."},"OnlyEn":"Default copy"}`,
		"de": `{"Home":{"greeting":"Hallo, {name}!"}}`,
	})
	if err != nil {
		t.Fatalf("CatalogFromMap: %v", err)
	}

	if got := cat.T("de", "Home.greeting", i18n.Param{Key: "name", Value: "Kitze"}); got != "Hallo, Kitze!" {
		t.Fatalf("de greeting got %q", got)
	}
	// Primary subtag fallback (de-AT -> de).
	if got := cat.T("de-AT", "Home.greeting", i18n.Param{Key: "name", Value: "Ada"}); got != "Hallo, Ada!" {
		t.Fatalf("de-AT greeting got %q", got)
	}
	// Default locale fallback + colon placeholder boundary safety (:count must NOT clobber :count_max!).
	if got := cat.T("de", "Home.items", i18n.Param{Key: "count", Value: "4"}); got != "You have 4 items (:count_max max)." {
		t.Fatalf("colon placeholder boundary failed: %q", got)
	}
	if got := cat.T("fr", "Missing.key"); got != "Missing.key" {
		t.Fatalf("missing key fallback got %q", got)
	}

	// Directory loader rejects symlinks escaping the catalog root.
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "evil.json")
	if err := os.WriteFile(outsideFile, []byte(`{"x":"y"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "en.json"), []byte(`{"hi":"Hello"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "de.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := i18n.CatalogFromDir(root, "en"); !errors.Is(err, i18n.ErrPathEscape) {
		t.Fatalf("expected ErrPathEscape on escaping symlink, got %v", err)
	}
}

func TestLaravelBotSafeLocaleRedirectAndContextNegotiation(t *testing.T) {
	t.Parallel()

	pkg := i18n.New(func(cfg *i18n.Config) {
		cfg.SupportedLocales = "en,de,fr,ja,ar"
		cfg.LocalizablePaths = "/,/tools,/tools/*"
		cfg.Messages = map[string]string{
			"en": `{"title":"Hello"}`,
			"de": `{"title":"Hallo"}`,
			"ar": `{"title":"مرحبا"}`,
		}
	})

	app := newTestApp(t, nil, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				handler := func(r *web.Request) *web.Response {
					st, _ := i18n.StateFromContext(r)
					svc := i18n.From(r)
					return web.JSON(map[string]any{
						"locale": st.Locale,
						"path":   st.Path,
						"dir":    st.Direction,
						"isBot":  st.IsBot,
						"title":  svc.T(st.Locale, "title"),
					})
				}
				route.Get("/", handler)
				route.Get("/tools/{slug}", handler)
				route.Get("/{locale}", handler)
				route.Get("/{locale}/tools/{slug}", handler)
			},
		},
	})

	// 1. Human German browser visiting / -> 302 to /de with Vary header!
	reqHuman := httptest.NewRequest(http.MethodGet, "/?ref=home", nil)
	reqHuman.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) Chrome/131.0")
	reqHuman.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	recHuman := httptest.NewRecorder()
	app.ServeHTTP(recHuman, reqHuman)

	if recHuman.Code != http.StatusFound || recHuman.Header().Get("Location") != "/de?ref=home" || recHuman.Header().Get("Vary") != i18n.LocaleVaryHeader {
		t.Fatalf("human redirect failed: code=%d loc=%q vary=%q", recHuman.Code, recHuman.Header().Get("Location"), recHuman.Header().Get("Vary"))
	}

	// 2. Googlebot with Accept-Language: de-DE MUST NOT be redirected and gets default "en"!
	reqBot := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBot.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)")
	reqBot.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	reqBot.Header.Set("CF-IPCountry", "DE")
	recBot := httptest.NewRecorder()
	app.ServeHTTP(recBot, reqBot)

	var botBody map[string]any
	_ = json.Unmarshal(recBot.Body.Bytes(), &botBody)
	if recBot.Code != http.StatusOK || botBody["locale"] != "en" || botBody["isBot"] != true || botBody["title"] != "Hello" {
		t.Fatalf("bot must stay on canonical default locale: code=%d body=%v", recBot.Code, botBody)
	}

	// 3. Explicit ?lang=ar query parameter suppresses redirect and resolves RTL Arabic!
	reqQuery := httptest.NewRequest(http.MethodGet, "/?lang=ar", nil)
	reqQuery.Header.Set("User-Agent", "Mozilla/5.0 Chrome/131.0")
	reqQuery.Header.Set("Accept-Language", "de-DE")
	recQuery := httptest.NewRecorder()
	app.ServeHTTP(recQuery, reqQuery)

	var qBody map[string]any
	_ = json.Unmarshal(recQuery.Body.Bytes(), &qBody)
	if recQuery.Code != http.StatusOK || qBody["locale"] != "ar" || qBody["dir"] != "rtl" || recQuery.Header().Get("Content-Language") != "ar" {
		t.Fatalf("query param override failed: code=%d body=%v cl=%q", recQuery.Code, qBody, recQuery.Header().Get("Content-Language"))
	}

	// 4. Explicit URL prefix /de/tools/compress resolves locale=de, path=/tools/compress!
	reqPrefix := httptest.NewRequest(http.MethodGet, "/de/tools/compress", nil)
	recPrefix := httptest.NewRecorder()
	app.ServeHTTP(recPrefix, reqPrefix)

	var pBody map[string]any
	_ = json.Unmarshal(recPrefix.Body.Bytes(), &pBody)
	if recPrefix.Code != http.StatusOK || pBody["locale"] != "de" || pBody["path"] != "/tools/compress" || pBody["title"] != "Hallo" {
		t.Fatalf("URL prefix negotiation failed: code=%d body=%v", recPrefix.Code, pBody)
	}
}
