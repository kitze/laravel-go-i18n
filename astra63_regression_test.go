package i18n_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"go.laravel.com/web"

	"github.com/kitze/laravel-go-i18n"
)

func TestRegionalDefaultFallbackAcrossLanguages(t *testing.T) {
	t.Parallel()

	cat, err := i18n.CatalogFromMap("en-US", map[string]string{
		"en":    `{"title":"Hello","shared":"BaseEN"}`,
		"en-US": `{"currency":"USD","shared":"US"}`,
		"de":    `{"subtitle":"Hallo"}`,
		"en-GB": `{"spelling":"Colour"}`,
	})
	if err != nil {
		t.Fatalf("CatalogFromMap: %v", err)
	}

	// Across languages (de -> en-US -> en): T, TryT, MergedMessages, and Namespace must agree.
	if got := cat.T("de", "title"); got != "Hello" {
		t.Fatalf("T(de, title) = %q, want Hello", got)
	}
	if got, ok := cat.TryT("de", "title"); !ok || got != "Hello" {
		t.Fatalf("TryT(de, title) = (%q, %v), want (Hello, true)", got, ok)
	}
	if got := cat.MergedMessages("de")["title"]; got != "Hello" {
		t.Fatalf("MergedMessages(de)[title] = %v, want Hello", got)
	}
	if got, ok := cat.Namespace("de", "title"); !ok || got != "Hello" {
		t.Fatalf("Namespace(de, title) = (%v, %v), want (Hello, true)", got, ok)
	}

	// Regional default currency still applies before primary en.
	if got := cat.T("de", "currency"); got != "USD" {
		t.Fatalf("T(de, currency) = %q, want USD", got)
	}
	if got := cat.T("de", "shared"); got != "US" {
		t.Fatalf("T(de, shared) = %q, want US", got)
	}
	if got := cat.MergedMessages("de")["shared"]; got != "US" {
		t.Fatalf("MergedMessages(de)[shared] = %v, want US", got)
	}

	// Same-language regional locale (en-GB -> en -> en-US): T and MergedMessages agree.
	if got := cat.T("en-GB", "shared"); got != "BaseEN" {
		t.Fatalf("T(en-GB, shared) = %q, want BaseEN", got)
	}
	if got := cat.MergedMessages("en-GB")["shared"]; got != "BaseEN" {
		t.Fatalf("MergedMessages(en-GB)[shared] = %v, want BaseEN", got)
	}
	if got := cat.T("en-GB", "currency"); got != "USD" {
		t.Fatalf("T(en-GB, currency) = %q, want USD", got)
	}
}

func TestMergedMessagesDottedKeyPrecedence(t *testing.T) {
	t.Parallel()

	// Case 1: literal dotted key in default, nested key in higher-priority locale.
	cat1, err := i18n.CatalogFromMap("en", map[string]string{
		"en": `{"home.title":"Welcome","home.sub":"BaseSub"}`,
		"de": `{"home":{"title":"Willkommen"}}`,
	})
	if err != nil {
		t.Fatalf("CatalogFromMap case 1: %v", err)
	}
	if got := cat1.T("de", "home.title"); got != "Willkommen" {
		t.Fatalf("case 1 T(de, home.title) = %q, want Willkommen", got)
	}
	if got, ok := cat1.Namespace("de", "home.title"); !ok || got != "Willkommen" {
		t.Fatalf("case 1 Namespace(de, home.title) = (%v, %v), want (Willkommen, true)", got, ok)
	}
	if _, literalStillPresent := cat1.MergedMessages("de")["home.title"]; literalStillPresent {
		t.Fatalf("case 1 MergedMessages(de) retained stale literal key home.title: %+v", cat1.MergedMessages("de"))
	}
	// Non-overridden literal dotted key from default remains available.
	if got, ok := cat1.Namespace("de", "home.sub"); !ok || got != "BaseSub" {
		t.Fatalf("case 1 Namespace(de, home.sub) = (%v, %v), want (BaseSub, true)", got, ok)
	}

	// Case 2: nested key in default, literal dotted key in higher-priority locale.
	cat2, err := i18n.CatalogFromMap("en", map[string]string{
		"en": `{"home":{"title":"Welcome","sub":"BaseSub"}}`,
		"de": `{"home.title":"Willkommen"}`,
	})
	if err != nil {
		t.Fatalf("CatalogFromMap case 2: %v", err)
	}
	if got := cat2.T("de", "home.title"); got != "Willkommen" {
		t.Fatalf("case 2 T(de, home.title) = %q, want Willkommen", got)
	}
	if got, ok := cat2.Namespace("de", "home.title"); !ok || got != "Willkommen" {
		t.Fatalf("case 2 Namespace(de, home.title) = (%v, %v), want (Willkommen, true)", got, ok)
	}
}

func TestDuplicateNormalizedLocalesRejected(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		entries map[string]string
	}{
		{
			name: "underscore_vs_hyphen",
			entries: map[string]string{
				"pt-BR": `{"title":"Primeiro"}`,
				"pt_BR": `{"title":"Segundo"}`,
			},
		},
		{
			name: "case_collision",
			entries: map[string]string{
				"EN": `{"title":"Upper"}`,
				"en": `{"title":"Lower"}`,
			},
		},
		{
			name: "whitespace_collision",
			entries: map[string]string{
				" de ": `{"title":"Spaced"}`,
				"de":   `{"title":"Plain"}`,
			},
		},
	}

	for _, tc := range cases {
		t.Run("CatalogFromMap/"+tc.name, func(t *testing.T) {
			if _, err := i18n.CatalogFromMap("en", tc.entries); !errors.Is(err, i18n.ErrInvalidCatalog) {
				t.Fatalf("CatalogFromMap(%v) err = %v, want ErrInvalidCatalog", tc.entries, err)
			}
		})
		t.Run("NewService/"+tc.name, func(t *testing.T) {
			cfg := i18n.DefaultConfig()
			cfg.Messages = tc.entries
			if _, err := i18n.NewService(cfg); !errors.Is(err, i18n.ErrInvalidCatalog) {
				t.Fatalf("NewService(%v) err = %v, want ErrInvalidCatalog", tc.entries, err)
			}
		})
	}

	// CatalogFromFS and CatalogFromDir also reject duplicate canonical locales.
	fsys := fstest.MapFS{
		"pt-BR.json": {Data: []byte(`{"title":"One"}`)},
		"pt_BR.json": {Data: []byte(`{"title":"Two"}`)},
	}
	if _, err := i18n.CatalogFromFS(fsys, "en"); !errors.Is(err, i18n.ErrInvalidCatalog) {
		t.Fatalf("CatalogFromFS duplicate locales err = %v, want ErrInvalidCatalog", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pt-BR.json"), []byte(`{"title":"One"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pt_BR.json"), []byte(`{"title":"Two"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := i18n.CatalogFromDir(dir, "en"); !errors.Is(err, i18n.ErrInvalidCatalog) {
		t.Fatalf("CatalogFromDir duplicate locales err = %v, want ErrInvalidCatalog", err)
	}

	// Inline Messages still intentionally override MessagesFS for the same locale.
	validFS := fstest.MapFS{
		"en.json": {Data: []byte(`{"title":"FromFS"}`)},
	}
	cfg := i18n.DefaultConfig()
	cfg.MessagesFS = validFS
	cfg.Messages = map[string]string{"en": `{"title":"FromInline"}`}
	svc, err := i18n.NewService(cfg)
	if err != nil {
		t.Fatalf("NewService inline override of FS failed: %v", err)
	}
	if got := svc.T("en", "title"); got != "FromInline" {
		t.Fatalf("inline override got %q, want FromInline", got)
	}
}

func TestInsertMapTypedCollectionIsolation(t *testing.T) {
	t.Parallel()

	cat := i18n.NewCatalog("en")
	labels := []string{"Original"}
	meta := map[string]string{"k": "v"}
	nums := []int{1, 2, 3}
	nested := map[string][]string{"tags": {"alpha"}}

	if err := cat.InsertMap("en", map[string]any{
		"labels": labels,
		"meta":   meta,
		"nums":   nums,
		"nested": nested,
	}); err != nil {
		t.Fatalf("InsertMap: %v", err)
	}

	// Mutate caller's original collections.
	labels[0] = "MutatedInput"
	meta["k"] = "mutated"
	nums[0] = 999
	nested["tags"][0] = "mutated"

	snap1 := cat.MergedMessages("en")
	if got := snap1["labels"].([]string)[0]; got != "Original" {
		t.Fatalf("labels leaked caller mutation: got %q", got)
	}
	if got := snap1["meta"].(map[string]string)["k"]; got != "v" {
		t.Fatalf("meta leaked caller mutation: got %q", got)
	}
	if got := snap1["nums"].([]int)[0]; got != 1 {
		t.Fatalf("nums leaked caller mutation: got %d", got)
	}
	if got := snap1["nested"].(map[string][]string)["tags"][0]; got != "alpha" {
		t.Fatalf("nested leaked caller mutation: got %q", got)
	}

	// Mutate returned snapshot and verify subsequent snapshots are unaffected.
	snap1["labels"].([]string)[0] = "MutatedSnap"
	snap1["meta"].(map[string]string)["k"] = "mutatedSnap"
	snap1["nums"].([]int)[0] = 777
	snap1["nested"].(map[string][]string)["tags"][0] = "mutatedSnap"

	snap2 := cat.MergedMessages("en")
	if got := snap2["labels"].([]string)[0]; got != "Original" {
		t.Fatalf("labels leaked snapshot mutation: got %q", got)
	}
	if got := snap2["meta"].(map[string]string)["k"]; got != "v" {
		t.Fatalf("meta leaked snapshot mutation: got %q", got)
	}
	if got := snap2["nums"].([]int)[0]; got != 1 {
		t.Fatalf("nums leaked snapshot mutation: got %d", got)
	}
	if got := snap2["nested"].(map[string][]string)["tags"][0]; got != "alpha" {
		t.Fatalf("nested leaked snapshot mutation: got %q", got)
	}
}

func TestRedirectPreservesEncodedPathSegments(t *testing.T) {
	t.Parallel()

	neg := i18n.GIFsDefault().WithLocalizablePaths("/tools/*")

	cases := []struct {
		name            string
		rawURI          string
		wantLocation    string
		wantEscapedPath string
		wantDecodedPath string
	}{
		{
			name:            "encoded_slash",
			rawURI:          "/tools/Jazz%2FBlues",
			wantLocation:    "/de/tools/Jazz%2FBlues",
			wantEscapedPath: "/de/tools/Jazz%2FBlues",
			wantDecodedPath: "/de/tools/Jazz/Blues",
		},
		{
			name:            "encoded_percent",
			rawURI:          "/tools/100%25",
			wantLocation:    "/de/tools/100%25",
			wantEscapedPath: "/de/tools/100%25",
			wantDecodedPath: "/de/tools/100%",
		},
		{
			name:            "encoded_space",
			rawURI:          "/tools/hello%20world",
			wantLocation:    "/de/tools/hello%20world",
			wantEscapedPath: "/de/tools/hello%20world",
			wantDecodedPath: "/de/tools/hello world",
		},
		{
			name:            "encoded_query_and_hash",
			rawURI:          "/tools/a%3Fb%23c?x=1",
			wantLocation:    "/de/tools/a%3Fb%23c?x=1",
			wantEscapedPath: "/de/tools/a%3Fb%23c",
			wantDecodedPath: "/de/tools/a?b#c",
		},
		{
			name:            "utf8_segment",
			rawURI:          "/tools/caf%C3%A9",
			wantLocation:    "/de/tools/caf%C3%A9",
			wantEscapedPath: "/de/tools/caf%C3%A9",
			wantDecodedPath: "/de/tools/café",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.rawURI, nil)
			req.Header.Set("Accept-Language", "de")
			dec := neg.RedirectDecision(web.NewRequest(req))
			if !dec.ShouldRedirect {
				t.Fatalf("expected redirect for %s", tc.rawURI)
			}
			if dec.Location != tc.wantLocation {
				t.Fatalf("Location = %q, want %q", dec.Location, tc.wantLocation)
			}
			parsed, err := url.Parse(dec.Location)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", dec.Location, err)
			}
			if parsed.EscapedPath() != tc.wantEscapedPath {
				t.Fatalf("EscapedPath = %q, want %q", parsed.EscapedPath(), tc.wantEscapedPath)
			}
			if parsed.Path != tc.wantDecodedPath {
				t.Fatalf("decoded Path = %q, want %q", parsed.Path, tc.wantDecodedPath)
			}
		})
	}
}

func TestHreflangEscapesPathnames(t *testing.T) {
	t.Parallel()

	neg, err := i18n.NewNegotiator("en", []string{"en", "de"})
	if err != nil {
		t.Fatalf("NewNegotiator: %v", err)
	}

	paths := []string{
		"/tools/What?Why#Examples",
		"/tools/hello world",
		"/tools/100% pure",
		"/tools/café",
	}

	for _, canonicalPath := range paths {
		links := neg.HreflangLinks(canonicalPath, "https://example.com")
		for _, link := range links {
			parsed, err := url.Parse(link.Href)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", link.Href, err)
			}
			if parsed.RawQuery != "" || parsed.Fragment != "" {
				t.Fatalf("hreflang %s for %q leaked query/fragment: href=%q query=%q frag=%q",
					link.Hreflang, canonicalPath, link.Href, parsed.RawQuery, parsed.Fragment)
			}
			wantDecoded := neg.LocalizedPath(link.Hreflang, canonicalPath)
			if link.Hreflang == "x-default" {
				wantDecoded = neg.LocalizedPath("en", canonicalPath)
			}
			if parsed.Path != wantDecoded {
				t.Fatalf("hreflang %s decoded path = %q, want %q (href=%q)", link.Hreflang, parsed.Path, wantDecoded, link.Href)
			}
		}
	}
}

func TestDetectLocaleMultipleAcceptLanguageFields(t *testing.T) {
	t.Parallel()

	neg := i18n.GIFsDefault()

	// Repeated fields with higher priority in second line.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Add("Accept-Language", "fr;q=0.2")
	req.Header.Add("Accept-Language", "de;q=1.0")
	if got, ok := neg.DetectLocale(web.NewRequest(req)); !ok || got != "de" {
		t.Fatalf("repeated Accept-Language got (%q, %v), want (de, true)", got, ok)
	}

	// Tie preservation across header lines.
	reqTie := httptest.NewRequest(http.MethodGet, "/", nil)
	reqTie.Header.Add("Accept-Language", "fr;q=0.8")
	reqTie.Header.Add("Accept-Language", "de;q=0.8")
	if got, ok := neg.DetectLocale(web.NewRequest(reqTie)); !ok || got != "fr" {
		t.Fatalf("tied repeated Accept-Language got (%q, %v), want (fr, true)", got, ok)
	}

	// Empty first field followed by valid second field.
	reqEmptyFirst := httptest.NewRequest(http.MethodGet, "/", nil)
	reqEmptyFirst.Header.Add("Accept-Language", "")
	reqEmptyFirst.Header.Add("Accept-Language", "ja;q=0.9")
	if got, ok := neg.DetectLocale(web.NewRequest(reqEmptyFirst)); !ok || got != "ja" {
		t.Fatalf("empty-first repeated Accept-Language got (%q, %v), want (ja, true)", got, ok)
	}

	// Equivalent behavior to comma-separated header.
	gotComma, okComma := neg.DetectLocaleFromHeaders("fr;q=0.2, de;q=1.0", "")
	gotMulti, okMulti := neg.DetectLocale(web.NewRequest(req))
	if gotComma != gotMulti || okComma != okMulti {
		t.Fatalf("mismatch between comma (%q,%v) and repeated (%q,%v)", gotComma, okComma, gotMulti, okMulti)
	}
}

func TestCountryFallbackRespectsLanguageExclusions(t *testing.T) {
	t.Parallel()

	neg := i18n.GIFsDefault()

	if got, ok := neg.DetectLocaleFromHeaders("de;q=0", "DE"); ok || got != "" {
		t.Fatalf("de;q=0 + DE = (%q, %v), want (\"\", false)", got, ok)
	}
	if got, ok := neg.DetectLocaleFromHeaders("de;q=0,fr;q=0.8", "DE"); !ok || got != "fr" {
		t.Fatalf("de;q=0,fr;q=0.8 + DE = (%q, %v), want (fr, true)", got, ok)
	}
	if got, ok := neg.DetectLocaleFromHeaders("fr;q=0", "DE"); !ok || got != "de" {
		t.Fatalf("fr;q=0 + DE = (%q, %v), want (de, true)", got, ok)
	}
	if got, ok := neg.DetectLocaleFromHeaders("*;q=0", "DE"); ok || got != "" {
		t.Fatalf("*;q=0 + DE = (%q, %v), want (\"\", false)", got, ok)
	}

	// Specificity: explicit regional positive preference beats broader exclusion when regional locale is supported.
	regNeg, err := i18n.NewNegotiator("en", []string{"en", "pt", "pt-BR"})
	if err != nil {
		t.Fatalf("NewNegotiator: %v", err)
	}
	if got, ok := regNeg.DetectLocaleFromHeaders("pt;q=0, pt-BR;q=0.8", "BR"); !ok || got != "pt-BR" {
		t.Fatalf("pt;q=0, pt-BR;q=0.8 = (%q, %v), want (pt-BR, true)", got, ok)
	}
	// When regional tag is not supported and its primary is explicitly excluded, do not fall back to the excluded primary.
	if got, ok := neg.DetectLocaleFromHeaders("de;q=0, de-AT;q=0.8", "DE"); ok || got != "" {
		t.Fatalf("de;q=0, de-AT;q=0.8 + DE = (%q, %v), want (\"\", false)", got, ok)
	}
}

func TestLocalizablePathWildcardSemantics(t *testing.T) {
	t.Parallel()

	negPrefix := i18n.GIFsDefault().WithLocalizablePaths("/products*")
	for _, p := range []string{"/products", "/products/new", "/products-sale"} {
		if !negPrefix.HasLocalizedEquivalent(p) {
			t.Errorf("/products* should match %q", p)
		}
	}
	if negPrefix.HasLocalizedEquivalent("/about") {
		t.Errorf("/products* should not match /about")
	}

	negSeg := i18n.GIFsDefault().WithLocalizablePaths("/products/*")
	for _, p := range []string{"/products", "/products/new"} {
		if !negSeg.HasLocalizedEquivalent(p) {
			t.Errorf("/products/* should match %q", p)
		}
	}
	if negSeg.HasLocalizedEquivalent("/products-sale") {
		t.Errorf("/products/* must not match /products-sale")
	}

	negExact := i18n.GIFsDefault().WithLocalizablePaths("/", "/pricing")
	if !negExact.HasLocalizedEquivalent("/") || !negExact.HasLocalizedEquivalent("/pricing") {
		t.Errorf("exact paths / and /pricing should match")
	}
	if negExact.HasLocalizedEquivalent("/pricing/pro") {
		t.Errorf("exact /pricing must not match /pricing/pro")
	}

	negAll := i18n.GIFsDefault().WithLocalizablePaths("*")
	if !negAll.HasLocalizedEquivalent("/anything/here") {
		t.Errorf("* should match /anything/here")
	}
}

func TestConfigSnapshotIsolation(t *testing.T) {
	t.Parallel()

	cfg := i18n.DefaultConfig()
	cfg.Messages = map[string]string{
		"en": `{"title":"Hello"}`,
	}
	cfg.ExtraBotTokens = []string{"custombot"}

	svc, err := i18n.NewService(cfg)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Mutate constructor input after NewService.
	cfg.Messages["en"] = `{"title":"MutatedInput"}`
	cfg.ExtraBotTokens[0] = "mutated-input"

	snap1 := svc.Config()
	if snap1.Messages["en"] != `{"title":"Hello"}` {
		t.Fatalf("Config().Messages leaked input mutation: %q", snap1.Messages["en"])
	}
	if !slices.Equal(snap1.ExtraBotTokens, []string{"custombot"}) {
		t.Fatalf("Config().ExtraBotTokens leaked input mutation: %v", snap1.ExtraBotTokens)
	}

	// Mutate returned snapshot.
	snap1.Messages["en"] = `{"title":"MutatedSnap"}`
	snap1.ExtraBotTokens[0] = "mutated-snap"

	snap2 := svc.Config()
	if snap2.Messages["en"] != `{"title":"Hello"}` {
		t.Fatalf("Config().Messages leaked snapshot mutation: %q", snap2.Messages["en"])
	}
	if !slices.Equal(snap2.ExtraBotTokens, []string{"custombot"}) {
		t.Fatalf("Config().ExtraBotTokens leaked snapshot mutation: %v", snap2.ExtraBotTokens)
	}

	// Concurrent snapshot reads and independent mutations under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iter := 0; iter < 50; iter++ {
				s := svc.Config()
				s.Messages["en"] = "changed"
				s.ExtraBotTokens[0] = "changed"
			}
		}()
	}
	wg.Wait()
}

func TestAcceptLanguageQualityGrammar(t *testing.T) {
	t.Parallel()

	// Valid HTTP qvalues.
	valid := i18n.ParseAcceptLanguage("de;q=0.5, fr;q=0.123, ja;q=1, es;q=1.000")
	if len(valid) != 4 {
		t.Fatalf("expected 4 valid entries, got %d: %+v", len(valid), valid)
	}
	if valid[0].Tag != "ja" || valid[1].Tag != "es" || valid[2].Tag != "de" || valid[3].Tag != "fr" {
		t.Fatalf("unexpected order for valid qvalues: %+v", valid)
	}

	// Invalid HTTP qvalues must be discarded.
	for _, bad := range []string{
		"de;q=1e0,fr;q=0.9",
		"de;q=0.1234,fr;q=0.9",
		"de;q=1.001,fr;q=0.9",
		"de;q=+0.5,fr;q=0.9",
		"de;q=.5,fr;q=0.9",
		"de;q=0.9999,fr;q=0.9",
	} {
		parsed := i18n.ParseAcceptLanguage(bad)
		if len(parsed) != 1 || parsed[0].Tag != "fr" {
			t.Fatalf("ParseAcceptLanguage(%q) = %+v, want only fr", bad, parsed)
		}
	}
}

func TestResolveRequestLocaleNilURL(t *testing.T) {
	t.Parallel()

	neg := i18n.GIFsDefault()
	wr := web.NewRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	wr.URL = nil

	if got := neg.ResolveRequestLocale(wr); got != "en" {
		t.Fatalf("ResolveRequestLocale(nil URL) = %q, want en", got)
	}
	// Also verify Middleware does not panic if invoked with a nil URL.
	svc, err := i18n.NewService(i18n.DefaultConfig())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	mw := i18n.Middleware{Service: svc}
	res := mw.Handle(wr, func(r *web.Request) *web.Response {
		return web.Text(i18n.LocaleFromContext(r))
	})
	if res == nil || !strings.Contains(string(res.Body), "en") {
		t.Fatalf("Middleware nil URL response = %+v", res)
	}
}
