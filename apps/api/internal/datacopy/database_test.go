package datacopy

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// 迁移脚本目录：相对本包（internal/datacopy）。
const migrationsDir = "../store/migrations"

// 三方言的建表脚本都要覆盖：只测一种方言会漏掉另两种脚本里的新表。
var migrationDialects = []string{"sqlite", "postgres", "mysql"}

// 建表语句：CREATE TABLE [IF NOT EXISTS] <表名> (
var createTableRe = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z0-9_"` + "`" + `]+)\s*\(`)

// 迁移执行器的账本表，不是业务表，不参与数据复制。
const migrationLedgerTable = "schema_migrations"

// TestCopyTablesCoverEveryMigratedTable 守住「新增表忘了登记进复制清单」这件事：
// 清单少一张表，迁移就静默丢掉那张表的数据。
func TestCopyTablesCoverEveryMigratedTable(t *testing.T) {
	for _, dialect := range migrationDialects {
		tables := migratedTables(t, dialect)
		if len(tables) == 0 {
			t.Fatalf("%s 建表脚本里没解析出任何表", dialect)
		}
		for _, table := range tables {
			if table == migrationLedgerTable {
				continue
			}
			if _, ok := specByName(table); !ok {
				t.Errorf("%s 的业务表 %s 没登记进 copyTables，迁移时这张表的数据不会搬到目标库", dialect, table)
			}
		}
	}
}

// TestCopyTablesHaveNoUnknownTable 反向检查：清单里写了脚本里没有的表名，
// 复制时会在目标库找不到这张表而报错。
func TestCopyTablesHaveNoUnknownTable(t *testing.T) {
	for _, dialect := range migrationDialects {
		tables := migratedTables(t, dialect)
		for _, spec := range copyTables {
			if !contains(tables, spec.name) {
				t.Errorf("copyTables 里的 %s 在 %s 建表脚本里不存在", spec.name, dialect)
			}
		}
	}
}

// TestCopyTablesDeclareSerialColumns 守住 postgres 的序列重置：
// 显式插入 id 不会推进自增序列，漏了 serialID 目标库后续插入会撞主键。
func TestCopyTablesDeclareSerialColumns(t *testing.T) {
	for _, dialect := range migrationDialects {
		for table, serialColumn := range serialColumns(t, dialect) {
			spec, ok := specByName(table)
			if !ok {
				t.Errorf("%s 的自增表 %s 没登记进 copyTables", dialect, table)
				continue
			}
			if spec.serialID != serialColumn {
				t.Errorf("%s 的表 %s 自增列是 %s，copyTables 里的 serialID 是 %q",
					dialect, table, serialColumn, spec.serialID)
			}
		}
	}
}

// TestCopyTablesDeclareConflictAndPrimaryKeys 每张表都要说清冲突目标与主键：
// 缺了主键就没法排序读取，缺了冲突目标就没法写「插入或更新」。
func TestCopyTablesDeclareConflictAndPrimaryKeys(t *testing.T) {
	for _, spec := range copyTables {
		if len(spec.primaryKey) == 0 {
			t.Errorf("表 %s 没声明主键", spec.name)
		}
		if len(spec.conflictCols) == 0 {
			t.Errorf("表 %s 没声明冲突目标", spec.name)
		}
	}
}

// TestCopyDatabaseCopiesEveryTable 端到端跑一遍整库复制：
// 源库每张业务表各放一行，复制到另一个 sqlite 库后逐表核对行数。
// 少复制一张表，这张表的行数就会对不上。
func TestCopyDatabaseCopiesEveryTable(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := openTestDB(t, filepath.Join(dir, "source.db"))
	dst := openTestDB(t, filepath.Join(dir, "target.db"))
	defer func() {
		if err := src.Close(); err != nil {
			t.Errorf("关源库: %v", err)
		}
		if err := dst.Close(); err != nil {
			t.Errorf("关目标库: %v", err)
		}
	}()

	seedEveryTable(t, src)

	result, err := CopyDatabase(ctx, src, dst)
	if err != nil {
		t.Fatalf("整库复制: %v", err)
	}

	copied := map[string]int{}
	for _, table := range result.Tables {
		copied[table.Table] = table.Rows
	}
	for _, spec := range copyTables {
		want := rowCount(t, src, spec.name)
		got := rowCount(t, dst, spec.name)
		if got != want {
			t.Errorf("表 %s 目标库有 %d 行，源库有 %d 行", spec.name, got, want)
		}
		if _, ok := copied[spec.name]; !ok {
			t.Errorf("复制结果里没有表 %s", spec.name)
		}
	}
	if len(result.Tables) != len(copyTables) {
		t.Errorf("复制结果列了 %d 张表，copyTables 有 %d 张", len(result.Tables), len(copyTables))
	}

	// users.avatar_file_id 指向后复制的 files，插入时留空、全部复制完再回填。
	var avatar any
	if err := dst.QueryRow(ctx, "SELECT avatar_file_id FROM users WHERE id = 1").Scan(&avatar); err != nil {
		t.Fatalf("读目标库的头像引用: %v", err)
	}
	if avatar != int64(1) {
		t.Errorf("目标库 users.avatar_file_id 是 %v，回填没有生效", avatar)
	}
}

func openTestDB(t *testing.T, path string) *store.DB {
	t.Helper()
	// sqlite 单写者：连接池固定一条连接，避免并发写撞锁。
	db, err := store.Open(store.Target{Driver: "sqlite", SQLitePath: path},
		store.PoolOptions{MaxOpen: 1, MaxIdle: 1})
	if err != nil {
		t.Fatalf("打开 sqlite 库 %s: %v", path, err)
	}
	return db
}

// seedEveryTable 给每张业务表塞一行数据，外键指向 users / roles / files / mail_messages。
func seedEveryTable(t *testing.T, db *store.DB) {
	t.Helper()
	ctx := context.Background()
	stmts := []string{
		"INSERT INTO files (id, storage_key, backend, filename, content_type, size_bytes, checksum_sha256, created_at, updated_at) " +
			"VALUES (1, 'seed/key', 'db', 'seed.bin', 'application/octet-stream', 3, 'seedsum', 100, 100)",
		"INSERT INTO users (id, username, password_hash, source, display_name, avatar_file_id, created_at, updated_at) " +
			"VALUES (1, 'seed-user', 'hash', 'local', '种子用户', 1, 100, 100)",
		"INSERT INTO user_roles (user_id, role_id, created_at, updated_at) " +
			"VALUES (1, (SELECT id FROM roles WHERE key = 'admin'), 100, 100)",
		"INSERT INTO user_tokens (id, user_id, name, token_hash, token_prefix, scope, created_at, updated_at) " +
			"VALUES (1, 1, '种子令牌', 'seed-hash', 'lc_seed', 'readwrite', 100, 100)",
		"INSERT INTO system_settings (key, value, created_at, updated_at) VALUES ('logging.level', '\"info\"', 100, 100)",
		"INSERT INTO file_contents (file_id, data, checksum_sha256, created_at, updated_at) " +
			"VALUES (1, X'010203', 'seedsum', 100, 100)",
		"INSERT INTO storage_migration_runs (id, from_driver, to_driver, status, created_at, updated_at) " +
			"VALUES (1, 'local', 'db', 'done', 100, 100)",
		"INSERT INTO file_migration_staging (file_id, run_id, new_storage_key, checksum_sha256, migrated_at, created_at, updated_at) " +
			"VALUES (1, 1, 'seed/new-key', 'seedsum', 100, 100, 100)",
		"INSERT INTO site_icon (id, file_id, created_at, updated_at) VALUES (1, 1, 100, 100)",
		"INSERT INTO operation_audits (id, actor_username, actor_display_name, method, path, status_code, created_at, updated_at) " +
			"VALUES (1, 'seed-user', '种子用户', 'GET', '/api/v1/me', 200, 100, 100)",
		"INSERT INTO ops_metric_samples (id, sampled_at, cpu_percent, mem_bytes, created_at) " +
			"VALUES (1, 100, 1.5, 1024, 100)",
		"INSERT INTO mail_messages (id, direction, subject, from_address, to_address, created_at, updated_at) " +
			"VALUES (1, 0, '种子邮件', 'from@example.com', '[\"to@example.com\"]', 100, 100)",
		"INSERT INTO mail_message_recipients (id, message_id, user_id, folder, is_read, status, created_at) " +
			"VALUES (1, 1, 1, 'inbox', 0, 0, 100)",
		"INSERT INTO mail_attachments (id, message_id, file_id, filename, content_type, size_bytes, created_at) " +
			"VALUES (1, 1, 1, 'seed.bin', 'application/octet-stream', 3, 100)",
		"INSERT INTO mail_folders (id, user_id, name, parent_id, created_at, updated_at) " +
			"VALUES (1, 1, '种子文件夹', 0, 100, 100)",
		"INSERT INTO mail_rules (id, user_id, name, priority, enabled, conditions, actions, created_at, updated_at) " +
			"VALUES (1, 1, '种子规则', 0, 1, '[]', '[]', 100, 100)",
		"INSERT INTO mail_reject_rules (id, kind, value, note, enabled, created_by, created_at, updated_at) " +
			"VALUES (1, 'domain', 'reject.example.com', '', 1, 1, 100, 100)",
		"INSERT INTO mail_user_reject_rules (id, user_id, kind, value, note, enabled, created_at, updated_at) " +
			"VALUES (1, 1, 'email', 'blocked@example.com', '', 1, 100, 100)",
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("插入种子数据（%s）: %v", stmt, err)
		}
	}
}

func rowCount(t *testing.T, db *store.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("统计表 %s 的行数: %v", table, err)
	}
	return n
}

func specByName(name string) (tableSpec, bool) {
	for _, spec := range copyTables {
		if spec.name == name {
			return spec, true
		}
	}
	return tableSpec{}, false
}

// migratedTables 解析建表脚本里定义的表名。
func migratedTables(t *testing.T, dialect string) []string {
	t.Helper()
	tables := map[string]bool{}
	for _, block := range createTableBlocks(t, dialect) {
		tables[block.name] = true
	}
	out := make([]string, 0, len(tables))
	for name := range tables {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// serialColumns 找出每张表的自增列名：sqlite 是 AUTOINCREMENT，postgres 是 BIGSERIAL，mysql 是 AUTO_INCREMENT。
func serialColumns(t *testing.T, dialect string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, block := range createTableBlocks(t, dialect) {
		for _, line := range block.body {
			upper := strings.ToUpper(line)
			if !strings.Contains(upper, "AUTOINCREMENT") &&
				!strings.Contains(upper, "BIGSERIAL") &&
				!strings.Contains(upper, "AUTO_INCREMENT") {
				continue
			}
			column := strings.Trim(line, " \t,")
			column = strings.Trim(column, "`\"")
			if idx := strings.IndexAny(column, " \t"); idx > 0 {
				column = column[:idx]
			}
			out[block.name] = column
			break
		}
	}
	return out
}

type tableBlock struct {
	name string
	body []string
}

// createTableBlocks 把建表脚本拆成「表名 + 表体各行」。
func createTableBlocks(t *testing.T, dialect string) []tableBlock {
	t.Helper()
	path := filepath.Join(migrationsDir, dialect, "0001_init.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读迁移脚本 %s: %v", path, err)
	}
	var blocks []tableBlock
	var current *tableBlock
	for _, line := range strings.Split(string(raw), "\n") {
		if match := createTableRe.FindStringSubmatch(line); match != nil {
			blocks = append(blocks, tableBlock{name: match[1]})
			current = &blocks[len(blocks)-1]
			continue
		}
		if current == nil {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.HasPrefix(trimmed, ")") {
			current = nil
			continue
		}
		current.body = append(current.body, trimmed)
	}
	return blocks
}
