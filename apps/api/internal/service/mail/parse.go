package mail

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"strings"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	"github.com/microcosm-cc/bluemonday"
)

// 消毒策略：HTML 正文走宽松策略（保留常见排版标签），主题与地址走严格策略（只留纯文本）。
var (
	htmlPolicy = bluemonday.UGCPolicy().
			SkipElementsContent("script", "object", "embed", "iframe", "frame", "frameset")
	strictPolicy = bluemonday.StrictPolicy()
)

// parsedMessage 是解析并消毒后的邮件内容。
type parsedMessage struct {
	Subject     string
	FromName    string
	FromAddress string
	ReplyTo     string
	To          []string
	Cc          []string
	Bcc         []string
	TextBody    string
	HtmlBody    string
	MessageID   string
	Attachments []parsedAttachment
}

// parsedAttachment 是解出来的附件内容，字节暂存在内存里，落库时转存文件存储服务。
type parsedAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// parseMessage 解析 MIME 报文并消毒。地址解析用标准库 net/mail，解析不出来直接报错：
// 塞空串糊过去会让发件人显示成空地址，界面看不出是伪造还是缺字段。
func parseMessage(raw []byte) (*parsedMessage, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("解析邮件头: %w", err)
	}
	out := &parsedMessage{
		MessageID: strings.TrimSpace(msg.Header.Get("Message-ID")),
	}

	froms, err := parseAddressList(msg.Header.Get("From"))
	if err != nil {
		return nil, fmt.Errorf("解析发件人: %w", err)
	}
	if len(froms) > 0 {
		out.FromName = sanitizeText(decodeDisplayName(froms[0].Name))
		out.FromAddress = sanitizeText(froms[0].Address)
	}

	replies, err := parseAddressList(msg.Header.Get("Reply-To"))
	if err != nil {
		return nil, fmt.Errorf("解析回复地址: %w", err)
	}
	if len(replies) > 0 {
		out.ReplyTo = sanitizeText(replies[0].Address)
	}

	out.To, err = addressStrings(msg.Header.Get("To"))
	if err != nil {
		return nil, fmt.Errorf("解析收件人: %w", err)
	}
	out.Cc, err = addressStrings(msg.Header.Get("Cc"))
	if err != nil {
		return nil, fmt.Errorf("解析抄送: %w", err)
	}
	out.Bcc, err = addressStrings(msg.Header.Get("Bcc"))
	if err != nil {
		return nil, fmt.Errorf("解析密送: %w", err)
	}

	subject, err := decodeHeaderText(msg.Header.Get("Subject"))
	if err != nil {
		return nil, fmt.Errorf("解析主题: %w", err)
	}
	out.Subject = sanitizeText(subject)

	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("解析邮件正文: %w", err)
	}
	err = entity.Walk(func(_ []int, e *message.Entity, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return collectPart(e, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// collectPart 按 MIME 类型归类一个实体：正文、HTML 正文或附件。
func collectPart(e *message.Entity, out *parsedMessage) error {
	contentType, params, err := e.Header.ContentType()
	if err != nil {
		// 没写 Content-Type 的部件按纯文本处理（RFC 的缺省行为），不因为缺个头就丢掉整封信。
		contentType, params = "text/plain", map[string]string{}
	}
	disposition, dispParams := "", map[string]string{}
	if raw := e.Header.Get("Content-Disposition"); raw != "" {
		disposition, dispParams, err = e.Header.ContentDisposition()
		if err != nil {
			return fmt.Errorf("解析内容处置方式: %w", err)
		}
	}
	if strings.HasPrefix(contentType, "multipart/") {
		// 容器本身没有内容，子部件由 Walk 继续访问。
		return nil
	}
	if disposition == "attachment" {
		return collectAttachment(e, out, contentType, dispParams, params)
	}
	switch contentType {
	case "text/plain":
		body, err := readText(e, params)
		if err != nil {
			return err
		}
		if out.TextBody == "" {
			out.TextBody = body
		}
	case "text/html":
		body, err := readText(e, params)
		if err != nil {
			return err
		}
		if out.HtmlBody == "" {
			out.HtmlBody = body
		}
	default:
		return collectAttachment(e, out, contentType, dispParams, params)
	}
	return nil
}

// collectAttachment 把非正文部分存成附件。
func collectAttachment(e *message.Entity, out *parsedMessage, contentType string, dispParams, params map[string]string) error {
	data, err := io.ReadAll(e.Body)
	if err != nil {
		return fmt.Errorf("读取附件内容: %w", err)
	}
	filename := dispParams["filename"]
	if filename == "" {
		filename = params["name"]
	}
	if filename == "" {
		filename = "attachment"
	}
	decoded, err := decodeHeaderText(filename)
	if err != nil {
		// 文件名解不开就退回固定名，不能因为一个附件名丢掉整个附件。
		filename = "attachment"
	} else {
		filename = decoded
	}
	out.Attachments = append(out.Attachments, parsedAttachment{
		Filename:    filename,
		ContentType: contentType,
		Data:        data,
	})
	return nil
}

// readText 按字符集读文本部件。
func readText(e *message.Entity, params map[string]string) (string, error) {
	label := params["charset"]
	if label == "" {
		data, err := io.ReadAll(e.Body)
		if err != nil {
			return "", fmt.Errorf("读取正文: %w", err)
		}
		return string(data), nil
	}
	r, err := charset.Reader(label, e.Body)
	if err != nil {
		return "", fmt.Errorf("按字符集 %s 读正文: %w", label, err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("读取正文: %w", err)
	}
	return string(data), nil
}

// parseAddressList 用标准库 net/mail 解析地址列表。
func parseAddressList(raw string) ([]mail.Address, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	addrs, err := mail.ParseAddressList(raw)
	if err != nil {
		return nil, fmt.Errorf("地址 %q 解析失败: %w", raw, err)
	}
	out := make([]mail.Address, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, *a)
	}
	return out, nil
}

// addressStrings 把地址头解析成地址串列表；地址头坏了要报错，不能当作没有收件人。
func addressStrings(raw string) ([]string, error) {
	addrs, err := parseAddressList(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.Address)
	}
	return out, nil
}

// decodeDisplayName 解出显示名里残留的 RFC 2047 编码词。
// 标准库只解码引号外的编码词：显示名写成 "=?utf-8?B?...?=" 这种带引号的形态时，
// net/mail 剥掉引号后交回来的仍是编码词原文。解不开就保留原文——显示名纯展示，
// 为它拒收整封信不值得，邮件客户端解不开时同样原样显示。
func decodeDisplayName(name string) string {
	decoded, err := decodeHeaderText(name)
	if err != nil {
		return name
	}
	return decoded
}

// decodeHeaderText 解 RFC 2047 编码的文本。
func decodeHeaderText(s string) (string, error) {
	if !strings.Contains(s, "=?") {
		return s, nil
	}
	decoder := mime.WordDecoder{}
	return decoder.DecodeHeader(s)
}

// sanitizeText 消毒主题、发件人名与地址：只保留纯文本，标签一律去掉。
func sanitizeText(s string) string {
	return strings.TrimSpace(strictPolicy.Sanitize(s))
}

// sanitizeHTML 消毒 HTML 正文。
func sanitizeHTML(s string) string {
	return htmlPolicy.Sanitize(s)
}
