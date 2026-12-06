package i18n

import (
	"maps"
	"strings"
)

const (
	DefaultLocale           = "en"
	DefaultCookieName       = "site_locale"
	DefaultCountryHeader    = "cf-ipcountry"
	DefaultQueryParam       = "lang"
	DefaultCookieMaxAgeSecs = 31_536_000 // 1 year
	LocaleVaryHeader        = "Accept-Language, CF-IPCountry, Cookie"
)

// DefaultGIFsLocales contains the 40 production locales shipped by default.
var DefaultGIFsLocales = []string{
	"en", "es", "pt", "de", "fr", "ja", "ko", "zh", "it", "nl", "pl", "tr", "ru", "sv", "hi", "uk",
	"id", "vi", "th", "cs", "ro", "da", "fi", "el", "mk", "hr", "sr", "bg", "hu", "sk", "sl", "bs",
	"sq", "nb", "lt", "lv", "et", "ms", "tl", "ca",
}

var nativeNames = map[string]string{
	"ar":      "العربية",
	"bg":      "Български",
	"bs":      "Bosanski",
	"ca":      "Català",
	"cs":      "Čeština",
	"da":      "Dansk",
	"de":      "Deutsch",
	"el":      "Ελληνικά",
	"en":      "English",
	"es":      "Español",
	"et":      "Eesti",
	"fa":      "فارسی",
	"fi":      "Suomi",
	"fr":      "Français",
	"he":      "עברית",
	"hi":      "हिन्दी",
	"hr":      "Hrvatski",
	"hu":      "Magyar",
	"id":      "Bahasa Indonesia",
	"it":      "Italiano",
	"ja":      "日本語",
	"ko":      "한국어",
	"lt":      "Lietuvių",
	"lv":      "Latviešu",
	"mk":      "Македонски",
	"ms":      "Bahasa Melayu",
	"nb":      "Norsk bokmål",
	"nl":      "Nederlands",
	"pl":      "Polski",
	"pt":      "Português",
	"pt-BR":   "Português (Brasil)",
	"pt-PT":   "Português (Portugal)",
	"ro":      "Română",
	"ru":      "Русский",
	"sk":      "Slovenčina",
	"sl":      "Slovenščina",
	"sq":      "Shqip",
	"sr":      "Српски",
	"sv":      "Svenska",
	"th":      "ไทย",
	"tl":      "Filipino",
	"tr":      "Türkçe",
	"uk":      "Українська",
	"ur":      "اردو",
	"vi":      "Tiếng Việt",
	"zh":      "简体中文",
	"zh-Hans": "简体中文",
	"zh-Hant": "繁體中文",
}

// NativeLocaleName returns the native display name for a locale code if known.
func NativeLocaleName(code string) (string, bool) {
	name, ok := nativeNames[NormalizeLocaleCode(code)]
	return name, ok
}

// IsRTLLocale reports whether code uses a right-to-left primary language subtag.
func IsRTLLocale(code string) bool {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return false
	}
	primary := trimmed
	if idx := strings.IndexAny(trimmed, "-_"); idx >= 0 {
		primary = trimmed[:idx]
	}
	switch strings.ToLower(primary) {
	case "ar", "he", "fa", "ur", "yi", "ps", "dv":
		return true
	default:
		return false
	}
}

// NormalizeLocaleCode normalizes a BCP 47 locale tag (e.g. "zh_tw" -> "zh-TW", "zh-hant" -> "zh-Hant", "PT-br" -> "pt-BR").
func NormalizeLocaleCode(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	rawParts := strings.FieldsFunc(trimmed, func(r rune) bool { return r == '-' || r == '_' })
	if len(rawParts) == 0 {
		return ""
	}
	out := make([]string, 0, len(rawParts))
	for i, part := range rawParts {
		if i == 0 {
			out = append(out, strings.ToLower(part))
		} else if len(part) == 4 && isASCIIAlpha(part) {
			out = append(out, strings.ToUpper(part[:1])+strings.ToLower(part[1:]))
		} else if len(part) == 2 && isASCIIAlpha(part) {
			out = append(out, strings.ToUpper(part))
		} else {
			out = append(out, strings.ToLower(part))
		}
	}
	return strings.Join(out, "-")
}

func isASCIIAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')) {
			return false
		}
	}
	return len(s) > 0
}

// DefaultCountryLocaleMap returns a fresh ISO 3166-1 alpha-2 country-to-locale fallback map.
func DefaultCountryLocaleMap() map[string]string {
	entries := []struct {
		locale    string
		countries []string
	}{
		{"bg", []string{"BG"}},
		{"bs", []string{"BA"}},
		{"ca", []string{"AD"}},
		{"cs", []string{"CZ"}},
		{"da", []string{"DK", "FO", "GL"}},
		{"de", []string{"DE", "AT", "LI"}},
		{"el", []string{"GR", "CY"}},
		{"es", []string{"ES", "MX", "AR", "CO", "CL", "PE", "VE", "EC", "GT", "CU", "BO", "DO", "HN", "PY", "SV", "NI", "CR", "PA", "UY"}},
		{"et", []string{"EE"}},
		{"fi", []string{"FI"}},
		{"fr", []string{"FR", "MC", "LU"}},
		{"hi", []string{"IN"}},
		{"hr", []string{"HR"}},
		{"hu", []string{"HU"}},
		{"id", []string{"ID"}},
		{"it", []string{"IT", "SM", "VA"}},
		{"ja", []string{"JP"}},
		{"ko", []string{"KR"}},
		{"lt", []string{"LT"}},
		{"lv", []string{"LV"}},
		{"mk", []string{"MK"}},
		{"ms", []string{"MY", "BN"}},
		{"nb", []string{"NO"}},
		{"nl", []string{"NL"}},
		{"pl", []string{"PL"}},
		{"pt", []string{"BR", "PT", "AO", "MZ"}},
		{"ro", []string{"RO", "MD"}},
		{"ru", []string{"RU", "BY", "KZ"}},
		{"sk", []string{"SK"}},
		{"sl", []string{"SI"}},
		{"sq", []string{"AL", "XK"}},
		{"sr", []string{"RS"}},
		{"sv", []string{"SE"}},
		{"th", []string{"TH"}},
		{"tl", []string{"PH"}},
		{"tr", []string{"TR"}},
		{"uk", []string{"UA"}},
		{"vi", []string{"VN"}},
		{"zh", []string{"CN", "TW", "HK", "MO"}},
	}
	m := make(map[string]string, 72)
	for _, e := range entries {
		for _, c := range e.countries {
			m[c] = e.locale
		}
	}
	return m
}

// DefaultLanguageAliases returns a fresh macrolanguage, legacy ISO-639, and regional/script alias map.
func DefaultLanguageAliases() map[string][]string {
	src := map[string][]string{
		"no":         {"nb"},
		"nn":         {"nb"},
		"fil":        {"tl"},
		"zh-hk":      {"zh-Hant", "zh"},
		"zh-tw":      {"zh-Hant", "zh"},
		"zh-mo":      {"zh-Hant", "zh"},
		"zh-hant":    {"zh-Hant", "zh"},
		"zh-hant-tw": {"zh-Hant", "zh"},
		"zh-hant-hk": {"zh-Hant", "zh"},
		"zh-hant-mo": {"zh-Hant", "zh"},
		"zh-cn":      {"zh-Hans", "zh"},
		"zh-sg":      {"zh-Hans", "zh"},
		"zh-hans":    {"zh-Hans", "zh"},
		"zh-hans-cn": {"zh-Hans", "zh"},
		"zh-hans-sg": {"zh-Hans", "zh"},
		"pt-br":      {"pt-BR", "pt"},
		"pt-pt":      {"pt-PT", "pt"},
		"iw":         {"he"},
		"in":         {"id"},
		"ji":         {"yi"},
		"mo":         {"ro"},
		"sh":         {"hr", "sr", "bs"},
	}
	out := make(map[string][]string, len(src))
	maps.Copy(out, src)
	return out
}
