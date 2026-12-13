package i18n

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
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
	keys, err := validateUniqueLocaleKeys(entries)
	if err != nil {
		return nil, err
	}
	cat := NewCatalog(defaultLocale)
	for _, loc := range keys {
		if err := cat.InsertJSON(loc, entries[loc]); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

func validateUniqueLocaleKeys(entries map[string]string) ([]string, error) {
	keys := make([]string, 0, len(entries))
	for loc := range entries {
		keys = append(keys, loc)
	}
	sort.Strings(keys)

	seen := make(map[string]string, len(keys))
	for _, loc := range keys {
		key := strings.ToLower(NormalizeLocaleCode(loc))
		if key == "" {
			return nil, fmt.Errorf("%w: locale code must not be empty", ErrInvalidCatalog)
		}
		if prev, exists := seen[key]; exists {
			return nil, fmt.Errorf("%w: duplicate locales %q and %q", ErrInvalidCatalog, prev, loc)
		}
		seen[key] = loc
	}
	return keys, nil
}

// CatalogFromFS loads top-level <locale>.json files from an fs.FS (e.g. embed.FS).
func CatalogFromFS(fsys fs.FS, defaultLocale string) (*MessageCatalog, error) {
	cat := NewCatalog(defaultLocale)
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]string)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		key := strings.ToLower(NormalizeLocaleCode(stem))
		if key != "" {
			if prev, exists := seen[key]; exists {
				return nil, fmt.Errorf("%w: duplicate locales %q and %q", ErrInvalidCatalog, prev, stem)
			}
			seen[key] = stem
		}
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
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

	root, err := os.OpenRoot(canonicalRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	entries, err := os.ReadDir(canonicalRoot)
	if err != nil {
		return nil, err
	}
	cat := NewCatalog(defaultLocale)
	seen := make(map[string]string)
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
		info, err := root.Stat(rel)
		if err != nil {
			if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "escapes") {
				return nil, fmt.Errorf("%w: %s: %v", ErrPathEscape, fullPath, err)
			}
			return nil, err
		}
		if info.IsDir() || !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		key := strings.ToLower(NormalizeLocaleCode(stem))
		if key != "" {
			if prev, exists := seen[key]; exists {
				return nil, fmt.Errorf("%w: duplicate locales %q and %q", ErrInvalidCatalog, prev, stem)
			}
			seen[key] = stem
		}
		f, err := root.Open(rel)
		if err != nil {
			if strings.Contains(err.Error(), "escapes") {
				return nil, fmt.Errorf("%w: %s: %v", ErrPathEscape, fullPath, err)
			}
			return nil, err
		}
		raw, readErr := io.ReadAll(f)
		_ = f.Close()
		if readErr != nil {
			return nil, readErr
		}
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

// fallbackOrder returns the deduplicated locale keys from highest to lowest lookup priority:
// [requested, requestedPrimary, default, defaultPrimary].
func (c *MessageCatalog) fallbackOrder(locale string) []string {
	norm := strings.ToLower(NormalizeLocaleCode(locale))
	defKey := strings.ToLower(c.defaultLocale)

	order := make([]string, 0, 4)
	add := func(k string) {
		if k == "" || slices.Contains(order, k) {
			return
		}
		order = append(order, k)
	}

	add(norm)
	if primary, _, hasSub := strings.Cut(norm, "-"); hasSub {
		add(primary)
	}
	add(defKey)
	if defPrimary, _, hasDefSub := strings.Cut(defKey, "-"); hasDefSub {
		add(defPrimary)
	}
	return order
}

// MergedMessages returns the deep-merged message map for locale overlaid on top of defaultLocale.
func (c *MessageCatalog) MergedMessages(locale string) map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()

	order := c.fallbackOrder(locale)
	base := make(map[string]any)
	for i := len(order) - 1; i >= 0; i-- {
		if m, ok := c.locales[order[i]]; ok {
			deepMerge(base, m)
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

	for _, locKey := range c.fallbackOrder(locale) {
		if m, ok := c.locales[locKey]; ok {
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
	// Remove lower-priority literal dotted keys that the overlay supplies via nested lookup,
	// so literal keys from a fallback locale never shadow higher-priority nested translations.
	for key := range base {
		if !strings.Contains(key, ".") {
			continue
		}
		if _, exact := overlay[key]; exact {
			continue
		}
		if _, exists := lookupValueInMap(overlay, key); exists {
			delete(base, key)
		}
	}

	for k, v := range overlay {
		if ovObj, isOvMap := v.(map[string]any); isOvMap {
			if baseObj, isBaseMap := base[k].(map[string]any); isBaseMap {
				deepMerge(baseObj, ovObj)
				continue
			}
			base[k] = cloneAnyMap(ovObj)
			continue
		}
		base[k] = cloneAnyValue(v)
	}
}

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return make(map[string]any)
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAnyValue(v)
	}
	return dst
}

func cloneAnyValue(v any) any {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string, bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, uintptr,
		float32, float64:
		return v
	case map[string]any:
		return cloneAnyMap(val)
	case []any:
		if val == nil {
			return []any(nil)
		}
		cp := make([]any, len(val))
		for i, elem := range val {
			cp[i] = cloneAnyValue(elem)
		}
		return cp
	case []string:
		return slices.Clone(val)
	case map[string]string:
		return maps.Clone(val)
	default:
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Slice:
			if rv.IsNil() {
				return v
			}
			cp := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
			for i := 0; i < rv.Len(); i++ {
				item := rv.Index(i)
				if !item.CanInterface() {
					cp.Index(i).Set(item)
					continue
				}
				cloned := cloneAnyValue(item.Interface())
				if cloned == nil {
					cp.Index(i).Set(reflect.Zero(rv.Type().Elem()))
				} else if cv := reflect.ValueOf(cloned); cv.Type().AssignableTo(rv.Type().Elem()) {
					cp.Index(i).Set(cv)
				} else {
					cp.Index(i).Set(item)
				}
			}
			return cp.Interface()
		case reflect.Map:
			if rv.IsNil() {
				return v
			}
			cp := reflect.MakeMapWithSize(rv.Type(), rv.Len())
			iter := rv.MapRange()
			for iter.Next() {
				val := iter.Value()
				if !val.CanInterface() {
					cp.SetMapIndex(iter.Key(), val)
					continue
				}
				cloned := cloneAnyValue(val.Interface())
				if cloned == nil {
					cp.SetMapIndex(iter.Key(), reflect.Zero(rv.Type().Elem()))
				} else if cv := reflect.ValueOf(cloned); cv.Type().AssignableTo(rv.Type().Elem()) {
					cp.SetMapIndex(iter.Key(), cv)
				} else {
					cp.SetMapIndex(iter.Key(), val)
				}
			}
			return cp.Interface()
		default:
			return v
		}
	}
}

func interpolate(tmpl string, params []Param) string {
	if len(params) == 0 {
		return tmpl
	}
	paramMap := make(map[string]string, len(params))
	colonKeys := make([]string, 0, len(params))
	for _, p := range params {
		if p.Key == "" {
			continue
		}
		if _, exists := paramMap[p.Key]; !exists {
			paramMap[p.Key] = p.Value
			colonKeys = append(colonKeys, p.Key)
		}
	}
	if len(paramMap) == 0 {
		return tmpl
	}
	// Sort colon keys longest-first so e.g. :count_max takes precedence over :count.
	for i := 1; i < len(colonKeys); i++ {
		for j := i; j > 0 && len(colonKeys[j]) > len(colonKeys[j-1]); j-- {
			colonKeys[j], colonKeys[j-1] = colonKeys[j-1], colonKeys[j]
		}
	}

	var b strings.Builder
	b.Grow(len(tmpl))
	for i := 0; i < len(tmpl); {
		switch tmpl[i] {
		case '{':
			if closeIdx := strings.IndexByte(tmpl[i+1:], '}'); closeIdx >= 0 {
				key := tmpl[i+1 : i+1+closeIdx]
				if val, ok := paramMap[key]; ok {
					b.WriteString(val)
					i += closeIdx + 2
					continue
				}
			}
			b.WriteByte('{')
			i++
		case ':':
			rest := tmpl[i+1:]
			matched := false
			for _, key := range colonKeys {
				if !strings.HasPrefix(rest, key) {
					continue
				}
				after := rest[len(key):]
				boundaryOK := true
				if len(after) > 0 {
					r, _ := utf8.DecodeRuneInString(after)
					if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
						boundaryOK = false
					}
				}
				if boundaryOK {
					b.WriteString(paramMap[key])
					i += 1 + len(key)
					matched = true
					break
				}
			}
			if !matched {
				b.WriteByte(':')
				i++
			}
		default:
			b.WriteByte(tmpl[i])
			i++
		}
	}
	return b.String()
}
