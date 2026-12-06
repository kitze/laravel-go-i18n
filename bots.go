package i18n

import "strings"

// DefaultBotTokens lists case-insensitive User-Agent substrings identifying search, social, AI,
// and CLI crawlers that must stay on the canonical default locale rather than being auto-redirected.
var DefaultBotTokens = []string{
	// Generic crawler markers
	"bot", "crawl", "spider", "slurp",
	// Major search engines & audit crawlers
	"googlebot", "bingbot", "duckduckbot", "applebot", "yandex", "baiduspider",
	"sogou", "mediapartners", "adsbot", "lighthouse", "pagespeed",
	// Social & messaging link-preview bots
	"twitterbot", "facebookexternalhit", "facebot", "linkedinbot",
	"slackbot", "discordbot", "whatsapp", "telegrambot",
	// AI crawlers & assistants
	"gptbot", "chatgpt-user", "oai-searchbot", "claudebot", "claude-web",
	"anthropic", "perplexity", "bytespider", "ccbot",
	// SEO tools & programmatic clients
	"ahrefs", "semrush", "mj12bot", "dotbot", "curl", "wget", "headless",
}

// IsBot reports whether userAgent matches a known search, social, AI, or CLI crawler.
func IsBot(userAgent string) bool {
	return IsBotWithExtra(userAgent, nil)
}

// IsBotWithExtra matches userAgent against DefaultBotTokens plus caller-supplied extra tokens.
func IsBotWithExtra(userAgent string, extraTokens []string) bool {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		return false
	}
	lower := strings.ToLower(ua)
	for _, tok := range DefaultBotTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	for _, tok := range extraTokens {
		t := strings.ToLower(strings.TrimSpace(tok))
		if t != "" && strings.Contains(lower, t) {
			return true
		}
	}
	return false
}
