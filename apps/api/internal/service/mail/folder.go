package mail

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// 系统文件夹名取自 store 层：邮件表与收件关联共用同一份定义，避免两处各写一套。
const (
	FolderInbox   = store.MailFolderInbox
	FolderSent    = store.MailFolderSent
	FolderDeleted = store.MailFolderDeleted
	FolderJunk    = store.MailFolderJunk
	FolderAds     = store.MailFolderAds
)

// systemFolders 是系统文件夹的完整集合。
var systemFolders = []string{FolderInbox, FolderSent, FolderDeleted, FolderJunk, FolderAds}

// ClearFolder 清空某个文件夹：删掉该文件夹下本人的全部收件关联行。
// 文件夹不存在（不是系统文件夹、也不是本人的自定义文件夹）按 mail_folder_not_found 处理。
func (s *MailService) ClearFolder(ctx context.Context, userID int64, folder string) error {
	folder = strings.TrimSpace(folder)
	if err := s.checkFolder(ctx, userID, folder); err != nil {
		return err
	}
	if _, err := s.db.ClearMailFolderMessages(ctx, userID, folder); err != nil {
		return fmt.Errorf("清空文件夹 %q: %w", folder, err)
	}
	return nil
}

// MarkFolderRead 把某个文件夹下本人的邮件全部标为已读。
func (s *MailService) MarkFolderRead(ctx context.Context, userID int64, folder string) error {
	folder = strings.TrimSpace(folder)
	if err := s.checkFolder(ctx, userID, folder); err != nil {
		return err
	}
	if _, err := s.db.MarkMailFolderRead(ctx, userID, folder); err != nil {
		return fmt.Errorf("把文件夹 %q 的邮件标为已读: %w", folder, err)
	}
	return nil
}

// IsSystemFolder 判断是否是系统文件夹。
func IsSystemFolder(folder string) bool {
	for _, f := range systemFolders {
		if folder == f {
			return true
		}
	}
	return false
}

// checkFolder 校验目标文件夹：系统文件夹直接放行；自定义文件夹必须属于当前用户。
func (s *MailService) checkFolder(ctx context.Context, userID int64, folder string) error {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		return fmt.Errorf("%w: 文件夹不能为空", faults.ErrMailFolderInvalid)
	}
	if IsSystemFolder(folder) {
		return nil
	}
	id, err := strconv.ParseInt(folder, 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("%w: 文件夹 %q 不是系统文件夹也不是文件夹 ID", faults.ErrMailFolderInvalid, folder)
	}
	if _, err := s.db.GetMailFolder(ctx, userID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 文件夹 %s", faults.ErrMailFolderNotFound, folder)
		}
		return fmt.Errorf("查文件夹 %s: %w", folder, err)
	}
	return nil
}

// isReservedMailboxName 判断名字是否与 IMAP 的系统邮箱保留名重名（大小写不敏感）。
// 自定义文件夹若与系统邮箱同名，IMAP 映射会把两套邮箱混在一起，所以 Web 与 IMAP 共用这条校验。
func isReservedMailboxName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "inbox", "sent", "junk", "trash", "ads":
		return true
	}
	return false
}

// CreateFolder 建自定义文件夹；重名、保留名、空名或父文件夹不可用都按 mail_folder_invalid 拒绝。
func (s *MailService) CreateFolder(ctx context.Context, userID int64, name string, parentID int64) (*domain.MailFolder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: 文件夹名不能为空", faults.ErrMailFolderInvalid)
	}
	if isReservedMailboxName(name) {
		return nil, fmt.Errorf("%w: 文件夹名 %q 与系统邮箱保留名重名", faults.ErrMailFolderInvalid, name)
	}
	if parentID < 0 {
		return nil, fmt.Errorf("%w: 父文件夹 ID 不能为负数", faults.ErrMailFolderInvalid)
	}
	folder := &domain.MailFolder{UserID: userID, Name: name, ParentID: parentID}
	if _, err := s.db.CreateMailFolder(ctx, folder); err != nil {
		// 用 %w 保留底层哨兵：IMAP 要按「重名」回 [ALREADYEXISTS]，其余按 [CANNOT]。
		if errors.Is(err, store.ErrMailFolderNameTaken) {
			return nil, fmt.Errorf("%w: %w", faults.ErrMailFolderInvalid, err)
		}
		if errors.Is(err, store.ErrInvalidValue) {
			return nil, fmt.Errorf("%w: %v", faults.ErrMailFolderInvalid, err)
		}
		return nil, fmt.Errorf("建文件夹 %q: %w", name, err)
	}
	return folder, nil
}

// RenameFolder 改自定义文件夹名；重名、保留名或空名按 mail_folder_invalid，非本人或不存在按 mail_folder_not_found。
func (s *MailService) RenameFolder(ctx context.Context, userID, folderID int64, name string) (*domain.MailFolder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: 文件夹名不能为空", faults.ErrMailFolderInvalid)
	}
	if isReservedMailboxName(name) {
		return nil, fmt.Errorf("%w: 文件夹名 %q 与系统邮箱保留名重名", faults.ErrMailFolderInvalid, name)
	}
	folder, err := s.db.RenameMailFolder(ctx, userID, folderID, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 文件夹 %d", faults.ErrMailFolderNotFound, folderID)
		}
		if errors.Is(err, store.ErrMailFolderNameTaken) {
			return nil, fmt.Errorf("%w: %w", faults.ErrMailFolderInvalid, err)
		}
		if errors.Is(err, store.ErrInvalidValue) {
			return nil, fmt.Errorf("%w: %v", faults.ErrMailFolderInvalid, err)
		}
		return nil, fmt.Errorf("改文件夹 %d 的名字: %w", folderID, err)
	}
	return folder, nil
}

// DeleteFolder 删自定义文件夹；里面的邮件移回收件箱，不删邮件本身。
func (s *MailService) DeleteFolder(ctx context.Context, userID, folderID int64) error {
	if err := s.db.DeleteMailFolder(ctx, userID, folderID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 文件夹 %d", faults.ErrMailFolderNotFound, folderID)
		}
		return fmt.Errorf("删文件夹 %d: %w", folderID, err)
	}
	return nil
}

// validateDomain 校验收信域名：不能为空，不能带空白、端口与 @。
func validateDomain(domain string) error {
	d := strings.TrimSpace(domain)
	if d == "" {
		return fmt.Errorf("域名为空")
	}
	if strings.ContainsAny(d, " \t\r\n:@") {
		return fmt.Errorf("域名 %q 含非法字符", domain)
	}
	return nil
}

// FolderView 是文件夹列表项：系统文件夹用固定字符串 ID 与 system=true，
// 自定义文件夹是完整的文件夹对象（id 为数字，带 user_id / parent_id / 时间戳）。
// system 字段始终输出：界面靠它区分系统文件夹与自定义文件夹。
type FolderView struct {
	ID        any    `json:"id"`
	Name      string `json:"name"`
	System    bool   `json:"system"`
	UserID    *int64 `json:"user_id,omitempty"`
	ParentID  *int64 `json:"parent_id,omitempty"`
	CreatedAt *int64 `json:"created_at,omitempty"`
	UpdatedAt *int64 `json:"updated_at,omitempty"`
}

// folderTotal 是一个文件夹连同所有子文件夹的合计。
type folderTotal struct {
	Count     int
	Unread    int
	SizeBytes int64
}

// FolderStats 返回当前用户每个文件夹的邮件数量、未读数量与占用字节数。
// 自定义文件夹按层级展示：显示路径是自顶层的名字链（test/test1），
// 父文件夹的数量、未读与大小含所有子文件夹；空文件夹也出现在结果里（数量 0）。
func (s *MailService) FolderStats(ctx context.Context, userID int64) (*domain.MailFolderStats, error) {
	custom, err := s.ListFolders(ctx, userID)
	if err != nil {
		return nil, err
	}
	stats, err := s.db.MailFolderStats(ctx, userID)
	if err != nil {
		return nil, err
	}
	direct := make(map[string]domain.MailFolderStat, len(stats))
	for _, st := range stats {
		direct[st.Folder] = st
	}
	children := make(map[int64][]domain.MailFolder, len(custom))
	for _, f := range custom {
		children[f.ParentID] = append(children[f.ParentID], f)
	}

	out := &domain.MailFolderStats{Folders: []domain.MailFolderStat{}}
	for _, name := range systemFolders {
		st := direct[name]
		st.Folder = name
		st.Name = name
		st.Path = name
		st.System = true
		out.Folders = append(out.Folders, st)
		out.TotalCount += st.Count
		out.TotalSizeBytes += st.SizeBytes
	}

	// 先算每个文件夹这棵子树的合计（自底向上），再按父先子后的顺序输出。
	totals := make(map[int64]folderTotal, len(custom))
	var sum func(parentID int64) folderTotal
	sum = func(parentID int64) folderTotal {
		total := folderTotal{}
		for _, f := range children[parentID] {
			key := strconv.FormatInt(f.ID, 10)
			st := direct[key]
			child := sum(f.ID)
			total.Count += st.Count + child.Count
			total.Unread += st.UnreadCount + child.Unread
			total.SizeBytes += st.SizeBytes + child.SizeBytes
			totals[f.ID] = folderTotal{
				Count:     st.Count + child.Count,
				Unread:    st.UnreadCount + child.Unread,
				SizeBytes: st.SizeBytes + child.SizeBytes,
			}
		}
		return total
	}
	sum(0)

	// 输出顺序：父文件夹先出现，子文件夹跟在后面。
	var walk func(parentID int64, parentPath string, depth int)
	walk = func(parentID int64, parentPath string, depth int) {
		for _, f := range children[parentID] {
			key := strconv.FormatInt(f.ID, 10)
			path := f.Name
			if parentPath != "" {
				path = parentPath + "/" + f.Name
			}
			st := direct[key]
			st.Folder = key
			st.Name = f.Name
			st.Path = path
			st.Depth = depth
			st.Count = totals[f.ID].Count
			st.UnreadCount = totals[f.ID].Unread
			st.SizeBytes = totals[f.ID].SizeBytes
			out.Folders = append(out.Folders, st)
			if depth == 0 {
				// 合计只算顶层文件夹：子文件夹的量已经含在父文件夹里。
				out.TotalCount += st.Count
				out.TotalSizeBytes += st.SizeBytes
			}
			walk(f.ID, path, depth+1)
		}
	}
	walk(0, "", 0)
	return out, nil
}

// FolderViews 把系统文件夹与自定义文件夹合成一份列表返回给界面。
func (s *MailService) FolderViews(ctx context.Context, userID int64) ([]FolderView, error) {
	custom, err := s.ListFolders(ctx, userID)
	if err != nil {
		return nil, err
	}
	views := make([]FolderView, 0, len(systemFolders)+len(custom))
	for _, f := range systemFolders {
		views = append(views, FolderView{ID: f, Name: f, System: true})
	}
	for _, f := range custom {
		views = append(views, FolderView{
			ID:        f.ID,
			Name:      f.Name,
			UserID:    &f.UserID,
			ParentID:  &f.ParentID,
			CreatedAt: &f.CreatedAt,
			UpdatedAt: &f.UpdatedAt,
		})
	}
	return views, nil
}
