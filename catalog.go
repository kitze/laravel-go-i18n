package i18n

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

var (
	// ErrInvalidConfig indicates invalid i18n configuration.
	ErrInvalidConfig = errors.New("i18n: invalid configuration")
	// ErrUnsupportedLocale indicates a locale not present in the supported list.
	ErrUnsupportedLocale = errors.New("i18n: unsupported locale")
	// ErrInvalidCatalog indicates malformed JSON or non-object root in a message catalog.
	ErrInvalidCatalog = errors.New("i18n: invalid message catalog")
	// ErrPathEscape indicates a symlink or file path escaped the catalog root directory.
	ErrPathEscape = errors.New("i18n: path escapes catalog root")
)

// Param is a named interpolation parameter for MessageCatalog.T.
type Param struct {
	Key   string
	Value string
}

// MessageCatalog stores nested JSON message dictionaries per locale with primary-subtag and
// default-locale fallback plus {param} and :param interpolation.
type MessageCatalog struct {
	mu            sync.RWMutex
	defaultLocale string
	locales       map[string]map[string]any
}

// NewCatalog creates an empty MessageCatalog with defaultLocale fallback.
func NewCatalog(defaultLocale string) *MessageCatalog {
	norm := NormalizeLocaleCode(defaultLocale)
	if norm == "" {
		norm = DefaultLocale
	}
	return &MessageCatalog{
		defaultLocale: norm,
		locales:       make(map[string]map[string]any),
	}
}

// CatalogFromMap loads a MessageCatalog from inline (locale -> JSON string) entries.
func CatalogFromMap(defaultLocale string, entries map[string]string) (*MessageCatalog, error) {
	cat := NewCatalog(defaultLocale)
	for loc, raw := range entries {
		if err := cat.InsertJSON(loc, raw); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

// CatalogFromFS loads top-level <locale>.json files from an fs.FS (e.g. embed.FS).
func CatalogFromFS(fsys fs.FS, defaultLocale string) (*MessageCatalog, error) {
	cat := NewCatalog(defaultLocale)
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if err := cat.InsertJSON(stem, string(raw)); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

// CatalogFromDir loads <locale>.json files from dir (non-recursive, skipping dotfiles and
// rejecting any symlink resolving outside dir).
func CatalogFromDir(dir, defaultLocale string) (*MessageCatalog, error) {
	canonicalRoot, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	canonicalRoot, err = filepath.Abs(canonicalRoot)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(canonicalRoot)
	if err != nil {
		return nil, err
	}
	cat := NewCatalog(defaultLocale)
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(canonicalRoot, name)
		resolved, err := filepath.EvalSymlinks(fullPath)
		if err != nil {
			return nil, err
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(canonicalRoot, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
			return nil, fmt.Errorf("%w: %s", ErrPathEscape, fullPath)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, err
		}
		if info.IsDir() || !strings.EqualFold(filepath.Ext(resolved), ".json") {
			continue
		}
		raw, err := os.ReadFile(resolved)
		if err != nil {
			return nil, err
		}
		stem := strings.TrimSuffix(filepath.Base(resolved), filepath.Ext(resolved))
		if err := cat.InsertJSON(stem, string(raw)); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

// InsertJSON parses and inserts a JSON object string for locale.
func (c *MessageCatalog) InsertJSON(locale, rawJSON string) error {
	var parsed any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return fmt.Errorf("%w for locale %q: %v", ErrInvalidCatalog, locale, err)
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return fmt.Errorf("%w for locale %q: root must be a JSON object", ErrInvalidCatalog, locale)
	}
	return c.InsertMap(locale, obj)
}

// InsertMap stores a pre-parsed map for locale.
func (c *MessageCatalog) InsertMap(locale string, messages map[string]any) error {
	norm := NormalizeLocaleCode(locale)
	if norm == "" {
		return fmt.Errorf("%w: locale code must not be empty", ErrInvalidCatalog)
	}
	c.mu.Lock()
	c.locales[strings.ToLower(norm)] = cloneAnyMap(messages)
	c.mu.Unlock()
	return nil
}

// DefaultLocale returns the catalog's fallback locale.
func (c *MessageCatalog) DefaultLocale() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.defaultLocale
}

// HasLocale reports whether locale has loaded messages.
func (c *MessageCatalog) HasLocale(locale string) bool {
	key := strings.ToLower(NormalizeLocaleCode(locale))
	c.mu.RLock()
	_, ok := c.locales[key]
	c.mu.RUnlock()
	return ok
}

// T looks up key for locale with primary-subtag and default-locale fallback, interpolating params
// (supporting both {name} and :name placeholders). Returns key itself if missing everywhere.
func (c *MessageCatalog) T(locale, key string, params ...Param) string {
	if out, ok := c.TryT(locale, key, params...); ok {
		return out
	}
	return key
}

// TryT looks up key and interpolates params, returning ("", false) when missing across all fallbacks.
func (c *MessageCatalog) TryT(locale, key string, params ...Param) (string, bool) {
	raw, ok := c.lookupRaw(locale, key)
	if !ok {
		return "", false
	}
	return interpolate(raw, params), true
}

// TMap looks up key interpolating parameters from a map.
func (c *MessageCatalog) TMap(locale, key string, params map[string]string) string {
	list := make([]Param, 0, len(params))
	for k, v := range params {
		list = append(list, Param{Key: k, Value: v})
	}
	return c.T(locale, key, list...)
}

// MergedMessages returns the deep-merged message map for locale overlaid on top of defaultLocale.
func (c *MessageCatalog) MergedMessages(locale string) map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()

	defKey := strings.ToLower(c.defaultLocale)
	base := cloneAnyMap(c.locales[defKey])

	norm := strings.ToLower(NormalizeLocaleCode(locale))
	if primary, _, hasSub := strings.Cut(norm, "-"); hasSub && primary != defKey {
		if pm, ok := c.locales[primary]; ok {
			deepMerge(base, pm)
		}
	}
	if norm != defKey {
		if lm, ok := c.locales[norm]; ok {
			deepMerge(base, lm)
		}
	}
	return base
}

// Namespace returns a single dot-separated namespace merged with defaultLocale fallback.
func (c *MessageCatalog) Namespace(locale, namespace string) (any, bool) {
	merged := c.MergedMessages(locale)
	return lookupValueInMap(merged, namespace)
}

func (c *MessageCatalog) lookupRaw(locale, key string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	norm := strings.ToLower(NormalizeLocaleCode(locale))
	if m, ok := c.locales[norm]; ok {
		if s, found := lookupStringInMap(m, key); found {
			return s, true
		}
	}
	if primary, _, hasSub := strings.Cut(norm, "-"); hasSub {
		if m, ok := c.locales[primary]; ok {
			if s, found := lookupStringInMap(m, key); found {
				return s, true
			}
		}
	}
	defKey := strings.ToLower(c.defaultLocale)
	if norm != defKey {
		if m, ok := c.locales[defKey]; ok {
			if s, found := lookupStringInMap(m, key); found {
				return s, true
			}
		}
	}
	return "", false
}

func lookupStringInMap(m map[string]any, key string) (string, bool) {
	v, ok := lookupValueInMap(m, key)
	if !ok {
		return "", false
	}
	s, isStr := v.(string)
	return s, isStr
}

func lookupValueInMap(m map[string]any, key string) (any, bool) {
	if exact, ok := m[key]; ok {
		return exact, true
	}
	parts := strings.Split(key, ".")
	var current any = m
	for _, seg := range parts {
		obj, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := obj[seg]
		if !exists {
			return nil, false
		}
		current = next
	}
	return current, true
}

func deepMerge(base, overlay map[string]any) {
	for k, v := range overlay {
		if ovObj, isOvMap := v.(map[string]any); isOvMap {
			if baseObj, isBaseMap := base[k].(map[string]any); isBaseMap {
				deepMerge(baseObj, ovObj)
				continue
			}
			base[k] = cloneAnyMap(ovObj)
			continue
		}
		base[k] = v
	}
}

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return make(map[string]any)
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		if sub, ok := v.(map[string]any); ok {
			dst[k] = cloneAnyMap(sub)
		} else {
			dst[k] = v
		}
	}
	return dst
}

func interpolate(tmpl string, params []Param) string {
	if len(params) == 0 {
		return tmpl
	}
	out := tmpl
	for _, p := range params {
		braceTok := "{" + p.Key + "}"
		if strings.Contains(out, braceTok) {
			out = strings.ReplaceAll(out, braceTok, p.Value)
		}
		colonTok := ":" + p.Key
		if strings.Contains(out, colonTok) {
			out = replaceColonPlaceholder(out, colonTok, p.Value)
		}
	}
	return out
}

func replaceColonPlaceholder(input, token, value string) string {
	var b strings.Builder
	b.Grow(len(input))
	rest := input
	for {
		idx := strings.Index(rest, token)
		if idx < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:idx])
		after := rest[idx+len(token):]
		boundaryOK := true
		if len(after) > 0 {
			r := rune(after[0])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
				boundaryOK = false
			}
		}
		if boundaryOK {
			b.WriteString(value)
		} else {
			b.WriteString(token)
		}
		rest = after
	}
	return b.String()
}
