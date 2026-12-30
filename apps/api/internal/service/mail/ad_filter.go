package mail

import (
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
)

// isAdvertisement 判断一封收信是不是广告：标题或正文命中任一关键词就算。
// 关键词按大小写不敏感的子串匹配，与收信规则的 contains 一致。
func isAdvertisement(cfg config.MailServerConfig, msg *parsedMessage) bool {
	keywords := adKeywords(cfg)
	if len(keywords) == 0 {
		return false
	}
	haystack := strings.ToLower(msg.Subject + "\n" + msg.TextBody + "\n" + msg.HtmlBody)
	for _, keyword := range keywords {
		if strings.Contains(haystack, keyword) {
			return true
		}
	}
	return false
}

// adKeywords 取广告判定关键词：去掉空白项，转成小写。
func adKeywords(cfg config.MailServerConfig) []string {
	out := make([]string, 0, len(cfg.AdKeywords))
	for _, keyword := range cfg.AdKeywords {
		keyword = strings.ToLower(strings.TrimSpace(keyword))
		if keyword == "" {
			continue
		}
		out = append(out, keyword)
	}
	return out
}
