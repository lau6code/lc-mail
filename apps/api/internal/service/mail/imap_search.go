package mail

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

func (s *imapSession) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	if options != nil && options.ReturnSave {
		return nil, imapCannot("不支持 SEARCHRES")
	}
	if err := validateSearchCriteria(criteria); err != nil {
		return nil, err
	}
	ctx := context.Background()
	recipients, err := s.selectedRecipients(ctx)
	if err != nil {
		return nil, err
	}
	maxSeq := uint32(len(recipients))
	maxUid := maxUID(recipients)
	needMessage := criteriaNeedsMessage(criteria)
	data := imap.SearchData{UID: kind == imapserver.NumKindUID}
	var seqSet imap.SeqSet
	var uidSet imap.UIDSet

	for i, r := range recipients {
		seqNum := uint32(i + 1)
		uid := imap.UID(r.MessageID)
		var msg *domain.MailMessage
		if needMessage {
			loaded, _, err := s.service.db.GetMailMessage(ctx, s.user.ID, r.MessageID)
			if err != nil {
				return nil, fmt.Errorf("取邮件 %d: %w", r.MessageID, err)
			}
			msg = loaded
		}
		candidate := searchCandidate{
			seqNum:    seqNum,
			uid:       uid,
			recipient: r,
			message:   msg,
			deleted:   s.deleted[r.MessageID],
			maxSeq:    maxSeq,
			maxUID:    maxUid,
		}
		if !candidate.matches(criteria) {
			continue
		}
		uidSet.AddNum(uid)
		var num uint32
		if kind == imapserver.NumKindSeq {
			seqSet.AddNum(seqNum)
			num = seqNum
		} else {
			num = uint32(uid)
		}
		if data.Min == 0 || num < data.Min {
			data.Min = num
		}
		if data.Max == 0 || num > data.Max {
			data.Max = num
		}
		data.Count++
	}
	if kind == imapserver.NumKindSeq {
		data.All = seqSet
	} else {
		data.All = uidSet
	}
	return &data, nil
}

// validateSearchCriteria 拒绝规格之外的搜索键：不支持就返回 tagged NO，不能假装没有结果。
func validateSearchCriteria(criteria *imap.SearchCriteria) error {
	if criteria.ModSeq != nil {
		return imapCannot("不支持 CONDSTORE 搜索")
	}
	if !criteria.SentSince.IsZero() || !criteria.SentBefore.IsZero() {
		return imapCannot("不支持按发信时间搜索")
	}
	if criteria.Larger != 0 || criteria.Smaller != 0 {
		return imapCannot("不支持按大小搜索")
	}
	for _, flag := range criteria.Flag {
		if !isSupportedSearchFlag(flag) {
			return imapCannot(fmt.Sprintf("不支持的搜索标志 %q", flag))
		}
	}
	for _, flag := range criteria.NotFlag {
		if !isSupportedSearchFlag(flag) {
			return imapCannot(fmt.Sprintf("不支持的搜索标志 %q", flag))
		}
	}
	for _, header := range criteria.Header {
		switch strings.ToLower(header.Key) {
		case "from", "to", "subject":
		default:
			return imapCannot(fmt.Sprintf("不支持的搜索头 %q", header.Key))
		}
	}
	for _, uidSet := range criteria.UID {
		if imap.IsSearchRes(uidSet) {
			return imapCannot("不支持 SEARCHRES")
		}
	}
	for i := range criteria.Not {
		if err := validateSearchCriteria(&criteria.Not[i]); err != nil {
			return err
		}
	}
	for i := range criteria.Or {
		for j := range criteria.Or[i] {
			if err := validateSearchCriteria(&criteria.Or[i][j]); err != nil {
				return err
			}
		}
	}
	return nil
}

func isSupportedSearchFlag(flag imap.Flag) bool {
	return isSeenFlag(flag) || isDeletedFlag(flag)
}

// criteriaNeedsMessage 判断条件是否依赖邮件正文/时间，不依赖时省掉逐封查库。
func criteriaNeedsMessage(criteria *imap.SearchCriteria) bool {
	if !criteria.Since.IsZero() || !criteria.Before.IsZero() {
		return true
	}
	if len(criteria.Header) > 0 || len(criteria.Body) > 0 || len(criteria.Text) > 0 {
		return true
	}
	for i := range criteria.Not {
		if criteriaNeedsMessage(&criteria.Not[i]) {
			return true
		}
	}
	for i := range criteria.Or {
		if criteriaNeedsMessage(&criteria.Or[i][0]) || criteriaNeedsMessage(&criteria.Or[i][1]) {
			return true
		}
	}
	return false
}

type searchCandidate struct {
	seqNum    uint32
	uid       imap.UID
	recipient domain.MailRecipient
	message   *domain.MailMessage
	deleted   bool
	maxSeq    uint32
	maxUID    imap.UID
}

func (c *searchCandidate) matches(criteria *imap.SearchCriteria) bool {
	for _, set := range criteria.SeqNum {
		normalized := normalizeSeqSet(set, c.maxSeq)
		if !normalized.Contains(c.seqNum) {
			return false
		}
	}
	for _, set := range criteria.UID {
		normalized := normalizeUIDSet(set, c.maxUID)
		if !normalized.Contains(c.uid) {
			return false
		}
	}
	if !c.matchesDate(criteria.Since, criteria.Before) {
		return false
	}
	for _, flag := range criteria.Flag {
		if !c.hasFlag(flag) {
			return false
		}
	}
	for _, flag := range criteria.NotFlag {
		if c.hasFlag(flag) {
			return false
		}
	}
	for _, header := range criteria.Header {
		if !c.matchesHeader(header.Key, header.Value) {
			return false
		}
	}
	for _, body := range criteria.Body {
		if !c.matchesBody(body) {
			return false
		}
	}
	for _, text := range criteria.Text {
		if !c.matchesText(text) {
			return false
		}
	}
	for i := range criteria.Not {
		if c.matches(&criteria.Not[i]) {
			return false
		}
	}
	for i := range criteria.Or {
		if !c.matches(&criteria.Or[i][0]) && !c.matches(&criteria.Or[i][1]) {
			return false
		}
	}
	return true
}

func (c *searchCandidate) hasFlag(flag imap.Flag) bool {
	switch {
	case isSeenFlag(flag):
		return c.recipient.IsRead
	case isDeletedFlag(flag):
		return c.deleted
	default:
		return false
	}
}

func (c *searchCandidate) matchesDate(since, before time.Time) bool {
	if since.IsZero() && before.IsZero() {
		return true
	}
	if c.message == nil {
		return false
	}
	msgDate := utcDate(time.Unix(c.message.ReceivedAt, 0).UTC())
	if !since.IsZero() && msgDate.Before(utcDate(since.UTC())) {
		return false
	}
	if !before.IsZero() && !msgDate.Before(utcDate(before.UTC())) {
		return false
	}
	return true
}

func utcDate(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func (c *searchCandidate) matchesHeader(key, value string) bool {
	if c.message == nil {
		return false
	}
	switch strings.ToLower(key) {
	case "from":
		return containsFold(c.message.FromName, value) || containsFold(c.message.FromAddress, value)
	case "to":
		return containsFold(strings.Join(c.message.ToAddress, ", "), value)
	case "subject":
		return containsFold(c.message.Subject, value)
	default:
		return false
	}
}

func (c *searchCandidate) matchesBody(value string) bool {
	if c.message == nil {
		return false
	}
	return containsFold(c.message.TextBody, value) || containsFold(c.message.HtmlBody, value)
}

func (c *searchCandidate) matchesText(value string) bool {
	if c.message == nil {
		return false
	}
	haystacks := []string{
		c.message.FromName,
		c.message.FromAddress,
		strings.Join(c.message.ToAddress, ", "),
		strings.Join(c.message.CcAddress, ", "),
		strings.Join(c.message.BccAddress, ", "),
		c.message.Subject,
		c.message.TextBody,
		c.message.HtmlBody,
	}
	for _, haystack := range haystacks {
		if containsFold(haystack, value) {
			return true
		}
	}
	return false
}

func containsFold(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}
