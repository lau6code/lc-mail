package mail

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message/textproto"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

func (s *imapSession) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	if len(options.BinarySection) > 0 || len(options.BinarySectionSize) > 0 {
		return imapCannot("不支持 BINARY")
	}
	if options.ModSeq || options.ChangedSince != 0 {
		return imapCannot("不支持 CONDSTORE")
	}
	ctx := context.Background()
	recipients, err := s.selectedRecipients(ctx)
	if err != nil {
		return err
	}
	normalized, err := normalizeNumSet(numSet, uint32(len(recipients)), maxUID(recipients))
	if err != nil {
		return err
	}
	markSeen := fetchMarksSeen(options)
	needRaw := fetchNeedsRaw(options)

	for i, r := range recipients {
		seqNum := uint32(i + 1)
		uid := imap.UID(r.MessageID)
		if !numSetContains(normalized, seqNum, uid) {
			continue
		}
		msg, _, err := s.service.db.GetMailMessage(ctx, s.user.ID, r.MessageID)
		if err != nil {
			return fmt.Errorf("取邮件 %d: %w", r.MessageID, err)
		}
		var raw []byte
		if needRaw {
			raw, err = s.service.rawMessage(ctx, msg)
			if err != nil {
				return err
			}
		}
		isRead := r.IsRead
		seenChanged := false
		if markSeen && !isRead {
			if err := s.service.db.SetMailMessageRead(ctx, s.user.ID, r.MessageID, true); err != nil {
				return fmt.Errorf("标记邮件 %d 已读: %w", r.MessageID, err)
			}
			isRead = true
			seenChanged = true
		}
		if err := writeFetchMessage(w, seqNum, uid, msg, raw, options, isRead, s.deleted[r.MessageID], seenChanged); err != nil {
			return err
		}
	}
	return nil
}

// fetchMarksSeen 判断本次 FETCH 是否会隐式设置 \Seen：请求了非 PEEK 的 BODY[...]。
func fetchMarksSeen(options *imap.FetchOptions) bool {
	for _, section := range options.BodySection {
		if !section.Peek {
			return true
		}
	}
	return false
}

// fetchNeedsRaw 判断本次 FETCH 是否需要把落库邮件重新拼成原始报文。
func fetchNeedsRaw(options *imap.FetchOptions) bool {
	return options.Envelope || options.BodyStructure != nil || options.RFC822Size || len(options.BodySection) > 0
}

func writeFetchMessage(
	w *imapserver.FetchWriter,
	seqNum uint32,
	uid imap.UID,
	msg *domain.MailMessage,
	raw []byte,
	options *imap.FetchOptions,
	isRead, deleted, seenChanged bool,
) error {
	resp := w.CreateMessage(seqNum)
	// 始终写 UID：UID STORE 的 FETCH 响应也必须带 UID，客户端才能把它对应回请求。
	resp.WriteUID(uid)
	if options.Flags || seenChanged {
		resp.WriteFlags(imapFlags(isRead, deleted))
	}
	if options.InternalDate {
		resp.WriteInternalDate(rawMessageDate(msg))
	}
	if options.RFC822Size {
		resp.WriteRFC822Size(int64(len(raw)))
	}
	if options.Envelope {
		envelope, err := imapEnvelopeFromRaw(raw)
		if err != nil {
			return err
		}
		resp.WriteEnvelope(envelope)
	}
	if options.BodyStructure != nil {
		resp.WriteBodyStructure(imapserver.ExtractBodyStructure(bytes.NewReader(raw)))
	}
	for _, section := range options.BodySection {
		data := imapserver.ExtractBodySection(bytes.NewReader(raw), section)
		wc := resp.WriteBodySection(section, int64(len(data)))
		if _, err := wc.Write(data); err != nil {
			if closeErr := wc.Close(); closeErr != nil {
				return fmt.Errorf("写 BODY 段失败: %v（关闭失败: %w）", err, closeErr)
			}
			return fmt.Errorf("写 BODY 段失败: %w", err)
		}
		if err := wc.Close(); err != nil {
			return fmt.Errorf("关闭 BODY 段失败: %w", err)
		}
	}
	return resp.Close()
}

func imapFlags(isRead, deleted bool) []imap.Flag {
	flags := make([]imap.Flag, 0, 2)
	if isRead {
		flags = append(flags, imap.FlagSeen)
	}
	if deleted {
		flags = append(flags, imap.FlagDeleted)
	}
	return flags
}

func imapEnvelopeFromRaw(raw []byte) (*imap.Envelope, error) {
	header, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return nil, fmt.Errorf("解析邮件头失败: %w", err)
	}
	return imapserver.ExtractEnvelope(header), nil
}

func (s *imapSession) Store(w *imapserver.FetchWriter, numSet imap.NumSet, flags *imap.StoreFlags, options *imap.StoreOptions) error {
	if err := s.rejectIfReadOnly("STORE"); err != nil {
		return err
	}
	if options != nil && options.UnchangedSince != 0 {
		return imapCannot("不支持 CONDSTORE")
	}
	seen, deleted := false, false
	for _, flag := range flags.Flags {
		switch {
		case isSeenFlag(flag):
			seen = true
		case isDeletedFlag(flag):
			deleted = true
		default:
			return imapCannot(fmt.Sprintf("不支持的邮件标志 %q", flag))
		}
	}
	ctx := context.Background()
	recipients, err := s.selectedRecipients(ctx)
	if err != nil {
		return err
	}
	normalized, err := normalizeNumSet(numSet, uint32(len(recipients)), maxUID(recipients))
	if err != nil {
		return err
	}
	for i, r := range recipients {
		seqNum := uint32(i + 1)
		if !numSetContains(normalized, seqNum, imap.UID(r.MessageID)) {
			continue
		}
		newRead, newDeleted := applyStoreFlags(flags.Op, seen, deleted, r.IsRead, s.deleted[r.MessageID])
		if newRead != r.IsRead {
			if err := s.service.db.SetMailMessageRead(ctx, s.user.ID, r.MessageID, newRead); err != nil {
				return fmt.Errorf("更新邮件 %d 的已读状态: %w", r.MessageID, err)
			}
		}
		if newDeleted {
			s.deleted[r.MessageID] = true
		} else {
			delete(s.deleted, r.MessageID)
		}
	}
	if flags.Silent {
		return nil
	}
	return s.Fetch(w, numSet, &imap.FetchOptions{Flags: true})
}

// applyStoreFlags 在「当前 \Seen + 当前 \Deleted」基础上执行 SET/ADD/DEL，返回新的两个状态。
func applyStoreFlags(op imap.StoreFlagsOp, wantSeen, wantDeleted, isRead, isDeleted bool) (bool, bool) {
	switch op {
	case imap.StoreFlagsSet:
		return wantSeen, wantDeleted
	case imap.StoreFlagsAdd:
		return isRead || wantSeen, isDeleted || wantDeleted
	case imap.StoreFlagsDel:
		return isRead && !wantSeen, isDeleted && !wantDeleted
	default:
		return isRead, isDeleted
	}
}

func isSeenFlag(flag imap.Flag) bool {
	return flagEqualFold(flag, imap.FlagSeen)
}

func isDeletedFlag(flag imap.Flag) bool {
	return flagEqualFold(flag, imap.FlagDeleted)
}

func flagEqualFold(a, b imap.Flag) bool {
	return strings.EqualFold(string(a), string(b))
}

// Expunge 移除当前邮箱里标了 \Deleted 的邮件。
// 只读邮箱（EXAMINE 打开）不做任何移除：\Deleted 只能由 STORE 标上，而只读邮箱拒绝 STORE，
// 所以这里本来就无可移除项。这样 CLOSE 命令（go-imap 用同一个入口实现）也能按
// RFC 9051 §6.4.1 的要求「不删邮件也不报错」。
func (s *imapSession) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	if s.readOnly {
		return nil
	}
	ctx := context.Background()
	recipients, err := s.selectedRecipients(ctx)
	if err != nil {
		return err
	}
	var uidFilter imap.UIDSet
	if uids != nil {
		if imap.IsSearchRes(*uids) {
			return imapCannot("不支持 SEARCHRES")
		}
		uidFilter = normalizeUIDSet(*uids, maxUID(recipients))
	}
	removedBefore := uint32(0)
	for i, r := range recipients {
		if !s.deleted[r.MessageID] {
			continue
		}
		if uids != nil && !uidFilter.Contains(imap.UID(r.MessageID)) {
			continue
		}
		if err := s.expungeMessage(ctx, r.MessageID); err != nil {
			return err
		}
		delete(s.deleted, r.MessageID)
		seqNum := uint32(i+1) - removedBefore
		if err := w.WriteExpunge(seqNum); err != nil {
			return err
		}
		removedBefore++
	}
	return nil
}

// expungeMessage 按当前邮箱决定 EXPUNGE 的去向：在 Trash 里永久删关联行，其他邮箱移入 Trash。
func (s *imapSession) expungeMessage(ctx context.Context, messageID int64) error {
	if s.selectedFolder == FolderDeleted {
		if err := s.service.db.DeleteMailRecipient(ctx, s.user.ID, messageID); err != nil {
			return fmt.Errorf("永久删除邮件 %d 的收件关联: %w", messageID, err)
		}
		return nil
	}
	if err := s.service.db.DeleteMailMessage(ctx, s.user.ID, messageID); err != nil {
		return fmt.Errorf("把邮件 %d 移入已删除: %w", messageID, err)
	}
	return nil
}
