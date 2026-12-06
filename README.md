# laravel-go-i18n

[![Go Reference](https://pkg.go.dev/badge/github.com/kitze/laravel-go-i18n.svg)](https://pkg.go.dev/github.com/kitze/laravel-go-i18n)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

SEO-safe localization for Laravel for Go: bot-aware locale negotiation, hreflang link helpers, Inertia locale props, and JSON message catalogs.

Built for [Laravel for Go (`go.laravel.com`)](https://go.laravel.com).

## Installation

```bash
go get github.com/kitze/laravel-go-i18n
```

## Key Features

- Bot-aware locale negotiation from URL prefixes, cookies, geo headers, and `Accept-Language` without hurting SEO crawlers.
- Automatic `hreflang` alternate link generation (`HreflangLink`) and localized path rewriting.
- Parameterized message catalog (`MessageCatalog`) with fallback chains and language alias normalization.
- Drop-in Laravel middleware and Inertia `LocaleProps` helpers.

## Quick Start

Register the package in your Laravel for Go `bootstrap/app.go`:

```go
package bootstrap

import (
	"github.com/kitze/laravel-go-i18n"
	laravel "go.laravel.com"
)

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			i18n.New(),
		},
	}
}

// Retrieve inside any handler:
// locale := i18n.From(r).Negotiator().ResolveRequestLocale(r)
```

## Verification

```bash
go vet ./...
go test -race -count=1 ./...
```

## License

MIT — see [LICENSE](LICENSE).
