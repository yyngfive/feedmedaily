package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	CleanupReviewStatePending = "pending"
	// CleanupReviewStateDeferred is retained only for migrating databases created
	// before manual deferral was removed from the product flow.
	CleanupReviewStateDeferred = "deferred"
	CleanupReviewStateKept     = "kept"
	CleanupReviewStateDeleted  = "deleted"
	CleanupReviewStateDOIClear = "doi_cleared"

	CleanupReviewMatchTitle       = "title_duplicate"
	CleanupReviewMatchDOIConflict = "doi_conflict"
	CleanupReviewMatchDOIUnclear  = "doi_uncertain"

	CleanupDecisionKeep          = "keep"
	CleanupDecisionDelete        = "delete"
	CleanupDecisionDeleteMatch   = "delete_match"
	CleanupDecisionClearDOI      = "clear_doi"
	CleanupDecisionClearMatchDOI = "clear_match_doi"

	CleanupOperationDeleteDuplicate = "delete_duplicate"
	CleanupOperationClearDOI        = "clear_doi"
	CleanupIdentityURL              = "url"
	CleanupIdentityDOI              = "doi"
)

var (
	ErrCleanupReviewNotFound = errors.New("cleanup review not found")
	ErrCleanupReviewConflict = errors.New("cleanup review is no longer pending")
	ErrCleanupKeyCollision   = errors.New("repairing the paper DOI would collide with another paper key")
)

// CleanupPaper 是清理扫描使用的论文快照。把分类状态和 Paper 一起返回，
// 让扫描层无需为每个候选重新查询最新分类。
type CleanupPaper struct {
	Paper      Paper
	Classified bool
}

// CleanupPaperSummary 是人工复核界面需要的最小论文信息，不暴露 raw_json。
type CleanupPaperSummary struct {
	ID            int64     `json:"id"`
	Title         string    `json:"title"`
	URL           string    `json:"url"`
	DOI           *string   `json:"doi"`
	Journal       *string   `json:"journal"`
	PublishedDate *string   `json:"published_date"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
	Classified    bool      `json:"classified"`
}

// CleanupReview 是一条持久化的人工复核项。candidate 始终是扫描到的未分类
// 文章；matched 是可选的已存在对照文章。
type CleanupReview struct {
	ID              int64                `json:"id"`
	Candidate       CleanupPaperSummary  `json:"candidate"`
	Matched         *CleanupPaperSummary `json:"matched,omitempty"`
	MatchType       string               `json:"match_type"`
	Reason          string               `json:"reason"`
	SuggestedAction string               `json:"suggested_action"`
	State           string               `json:"state"`
	Decision        *string              `json:"decision,omitempty"`
	CreatedAt       time.Time            `json:"created_at"`
	DecidedAt       *time.Time           `json:"decided_at,omitempty"`
}

// CleanupReviewDraft 是扫描层写入人工队列的窄接口。
type CleanupReviewDraft struct {
	GroupKey         string
	CandidatePaperID int64
	MatchedPaperID   int64
	MatchType        string
	Reason           string
	SuggestedAction  string
}

// CleanupOperation 是清理事务执行的确定性操作。CanonicalPaperID 仅用于
// delete_duplicate，clear_doi 操作将其置零。
type CleanupOperation struct {
	Kind             string
	CandidatePaperID int64
	CanonicalPaperID int64
	Identity         string
	Reason           string
}

type CleanupApplyResult struct {
	DeletedDuplicates int
	RepairedDOI       int
	Skipped           int
}

type CleanupDecisionResult struct {
	ReviewID       int64  `json:"review_id"`
	PaperID        int64  `json:"paper_id"`
	Decision       string `json:"decision"`
	Deleted        bool   `json:"deleted"`
	DeletedPaperID int64  `json:"deleted_paper_id,omitempty"`
	DOICleared     bool   `json:"doi_cleared"`
}

func (s *Store) UnclassifiedPaperCount() (int, error) {
	var count int
	query := `SELECT COUNT(*) FROM papers`
	if len(s.classificationColumns) > 0 {
		query = `SELECT COUNT(*) FROM papers p WHERE NOT EXISTS (SELECT 1 FROM classifications c WHERE c.paper_id = p.id)`
	}
	if err := s.db.QueryRow(query).Scan(&count); err != nil {
		return 0, fmt.Errorf("count unclassified papers: %w", err)
	}
	return count, nil
}

// ListPapersForCleanup 批量读取论文和分类存在性，供全库清理扫描使用。
func (s *Store) ListPapersForCleanup() ([]CleanupPaper, error) {
	if len(s.paperColumns) == 0 {
		return []CleanupPaper{}, nil
	}
	rows, err := s.db.Query(s.cleanupPaperSelectSQL())
	if err != nil {
		return nil, fmt.Errorf("query papers for cleanup: %w", err)
	}
	defer rows.Close()

	papers := []CleanupPaper{}
	for rows.Next() {
		base, err := scanPaperRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan paper for cleanup: %w", err)
		}
		paper, err := paperFromPaperRow(base)
		if err != nil {
			return nil, fmt.Errorf("parse paper for cleanup: %w", err)
		}
		papers = append(papers, CleanupPaper{Paper: paper})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate papers for cleanup: %w", err)
	}

	classified := map[int64]struct{}{}
	if len(s.classificationColumns) > 0 {
		classificationRows, err := s.db.Query(`SELECT DISTINCT paper_id FROM classifications`)
		if err != nil && !isMissingSQLiteTable(err) {
			return nil, fmt.Errorf("query classified papers for cleanup: %w", err)
		}
		if err == nil {
			defer classificationRows.Close()
			for classificationRows.Next() {
				var paperID int64
				if err := classificationRows.Scan(&paperID); err != nil {
					return nil, fmt.Errorf("scan classified paper for cleanup: %w", err)
				}
				classified[paperID] = struct{}{}
			}
			if err := classificationRows.Err(); err != nil {
				return nil, fmt.Errorf("iterate classified papers for cleanup: %w", err)
			}
		}
	}
	for index := range papers {
		_, papers[index].Classified = classified[papers[index].Paper.ID]
	}
	return papers, nil
}

// CleanupReviewStates 返回每个候选论文最近一次复核状态，用于重复扫描时
// 保留 pending 队列，不把人工未处理项重新送入分类器。
func (s *Store) CleanupReviewStates() (map[int64]string, error) {
	result := map[int64]string{}
	rows, err := s.db.Query(`
		SELECT candidate_paper_id,
		       CASE WHEN state = ? THEN ? ELSE state END
		FROM cleanup_reviews
	`, CleanupReviewStateDeferred, CleanupReviewStatePending)
	if err != nil {
		if isMissingSQLiteTable(err) {
			return result, nil
		}
		return nil, fmt.Errorf("query cleanup review states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var paperID int64
		var state string
		if err := rows.Scan(&paperID, &state); err != nil {
			return nil, fmt.Errorf("scan cleanup review state: %w", err)
		}
		if previous, exists := result[paperID]; !exists || cleanupReviewStatePriority(state) > cleanupReviewStatePriority(previous) {
			result[paperID] = state
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cleanup review states: %w", err)
	}
	return result, nil
}

func (s *Store) CountCleanupReviews(state string) (int, error) {
	var count int
	var err error
	if strings.TrimSpace(state) == "" {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM cleanup_reviews`).Scan(&count)
	} else {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM cleanup_reviews WHERE state = ?`, state).Scan(&count)
	}
	if err != nil {
		if isMissingSQLiteTable(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("count cleanup reviews: %w", err)
	}
	return count, nil
}

// UpsertCleanupReview 保留已解决记录的审计状态；同一候选重新变成未分类
// 时，扫描层可以读取该记录并再次尝试分类，而不会丢掉历史决定。
func (s *Store) UpsertCleanupReview(draft CleanupReviewDraft, now time.Time) (int64, error) {
	if strings.TrimSpace(draft.GroupKey) == "" {
		return 0, fmt.Errorf("cleanup review group key cannot be blank")
	}
	var matched any
	if draft.MatchedPaperID > 0 {
		matched = draft.MatchedPaperID
	}
	_, err := s.db.Exec(`
		INSERT INTO cleanup_reviews (
			group_key, candidate_paper_id, matched_paper_id, match_type,
			reason, suggested_action, state, created_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(group_key) DO UPDATE SET
			candidate_paper_id = excluded.candidate_paper_id,
			matched_paper_id = excluded.matched_paper_id,
			match_type = excluded.match_type,
			reason = excluded.reason,
			suggested_action = excluded.suggested_action
	`, draft.GroupKey, draft.CandidatePaperID, matched, draft.MatchType, draft.Reason, draft.SuggestedAction, CleanupReviewStatePending, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, fmt.Errorf("upsert cleanup review: %w", err)
	}
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM cleanup_reviews WHERE group_key = ?`, draft.GroupKey).Scan(&id); err != nil {
		return 0, fmt.Errorf("read cleanup review id: %w", err)
	}
	return id, nil
}

func cleanupReviewStatePriority(state string) int {
	switch state {
	case CleanupReviewStatePending:
		return 3
	default:
		return 1
	}
}

// CleanupTitleReviewGroupKey derives the direction-independent review key for a
// title-duplicate pair. One row per pair means a keep decision covers both scan
// directions instead of generating a mirrored review for the other paper.
func CleanupTitleReviewGroupKey(left int64, right int64) string {
	if left > right {
		left, right = right, left
	}
	return "title:" + strconv.FormatInt(left, 10) + ":" + strconv.FormatInt(right, 10)
}

func (s *Store) ListCleanupReviews(state string) ([]CleanupReview, error) {
	return s.queryCleanupReviews(strings.TrimSpace(state), nil)
}

func (s *Store) CleanupReviewByID(id int64) (*CleanupReview, error) {
	items, err := s.queryCleanupReviews("", &id)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrCleanupReviewNotFound
	}
	return &items[0], nil
}

func (s *Store) queryCleanupReviews(state string, id *int64) ([]CleanupReview, error) {
	query := fmt.Sprintf(`
		SELECT
			r.id, r.matched_paper_id, r.match_type, r.reason, r.suggested_action,
			r.state, r.decision, r.created_at, r.decided_at,
			p.id, p.title, p.url, p.doi, p.journal, p.published_date, p.first_seen_at,
			EXISTS (SELECT 1 FROM classifications cp WHERE cp.paper_id = p.id),
			m.id, m.title, m.url, m.doi, m.journal, m.published_date, m.first_seen_at,
			EXISTS (SELECT 1 FROM classifications cm WHERE cm.paper_id = m.id)
		FROM cleanup_reviews r
		JOIN papers p ON p.id = r.candidate_paper_id
		LEFT JOIN papers m ON m.id = r.matched_paper_id
		%s
		ORDER BY CASE r.state WHEN '%s' THEN 0 WHEN '%s' THEN 1 ELSE 2 END,
			r.created_at DESC, r.id DESC
	`, cleanupReviewWhere(state, id), CleanupReviewStatePending, CleanupReviewStateDeferred)
	args := cleanupReviewArgs(state, id)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		if isMissingSQLiteTable(err) {
			return []CleanupReview{}, nil
		}
		return nil, fmt.Errorf("query cleanup reviews: %w", err)
	}
	defer rows.Close()

	items := []CleanupReview{}
	for rows.Next() {
		var item CleanupReview
		var matchedID sql.NullInt64
		var decision sql.NullString
		var createdAt string
		var decidedAt sql.NullString
		var candidate CleanupPaperSummary
		var candidateDOI, candidateJournal, candidatePublished sql.NullString
		var candidateFirstSeen string
		var candidateClassified int64
		var matchedPaperID sql.NullInt64
		var matchedTitle, matchedURL, matchedDOI, matchedJournal, matchedPublished, matchedFirstSeen sql.NullString
		var matchedClassified int64
		if err := rows.Scan(
			&item.ID, &matchedID, &item.MatchType, &item.Reason, &item.SuggestedAction,
			&item.State, &decision, &createdAt, &decidedAt,
			&candidate.ID, &candidate.Title, &candidate.URL, &candidateDOI, &candidateJournal, &candidatePublished, &candidateFirstSeen,
			&candidateClassified,
			&matchedPaperID, &matchedTitle, &matchedURL, &matchedDOI, &matchedJournal, &matchedPublished, &matchedFirstSeen,
			&matchedClassified,
		); err != nil {
			return nil, fmt.Errorf("scan cleanup review: %w", err)
		}
		parsedCreatedAt, err := parseTime(createdAt)
		if err != nil {
			return nil, fmt.Errorf("parse cleanup review created_at: %w", err)
		}
		candidate.DOI = nullableString(candidateDOI)
		candidate.Journal = nullableString(candidateJournal)
		candidate.PublishedDate = nullableString(candidatePublished)
		candidate.Classified = candidateClassified != 0
		candidate.FirstSeenAt, err = parseTime(candidateFirstSeen)
		if err != nil {
			return nil, fmt.Errorf("parse cleanup candidate first_seen_at: %w", err)
		}
		item.Candidate = candidate
		item.Decision = nullableString(decision)
		item.CreatedAt = parsedCreatedAt
		if decidedAt.Valid && strings.TrimSpace(decidedAt.String) != "" {
			parsed, err := parseTime(decidedAt.String)
			if err != nil {
				return nil, fmt.Errorf("parse cleanup review decided_at: %w", err)
			}
			item.DecidedAt = &parsed
		}
		if matchedID.Valid && matchedPaperID.Valid {
			matchedFirstSeenAt, err := parseTime(matchedFirstSeen.String)
			if err != nil {
				return nil, fmt.Errorf("parse cleanup matched first_seen_at: %w", err)
			}
			item.Matched = &CleanupPaperSummary{
				ID:            matchedPaperID.Int64,
				Title:         matchedTitle.String,
				URL:           matchedURL.String,
				DOI:           nullableString(matchedDOI),
				Journal:       nullableString(matchedJournal),
				PublishedDate: nullableString(matchedPublished),
				FirstSeenAt:   matchedFirstSeenAt,
				Classified:    matchedClassified != 0,
			}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cleanup reviews: %w", err)
	}
	return items, nil
}

func cleanupReviewWhere(state string, id *int64) string {
	conditions := []string{}
	if state != "" {
		conditions = append(conditions, "r.state = ?")
	}
	if id != nil {
		conditions = append(conditions, "r.id = ?")
	}
	if len(conditions) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(conditions, " AND ")
}

func cleanupReviewArgs(state string, id *int64) []any {
	args := []any{}
	if state != "" {
		args = append(args, state)
	}
	if id != nil {
		args = append(args, *id)
	}
	return args
}

// ApplyCleanupOperations 在一个 SQLite 事务内执行确定性清理。每条删除
// 都再次确认候选仍未分类，避免扫描期间的外部写入被误删。
func (s *Store) ApplyCleanupOperations(ctx context.Context, operations []CleanupOperation, now time.Time) (CleanupApplyResult, error) {
	result := CleanupApplyResult{}
	if len(operations) == 0 {
		return result, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, fmt.Errorf("begin cleanup transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, operation := range operations {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		candidate, err := s.paperByIDTx(tx, operation.CandidatePaperID)
		if err != nil {
			return result, err
		}
		if candidate == nil || s.paperHasClassificationTx(tx, operation.CandidatePaperID) {
			result.Skipped++
			continue
		}
		switch operation.Kind {
		case CleanupOperationDeleteDuplicate:
			if operation.CanonicalPaperID <= 0 || operation.CanonicalPaperID == operation.CandidatePaperID {
				return result, fmt.Errorf("invalid cleanup canonical paper for %s: canonical paper id %d", paperRecordLabel(*candidate), operation.CanonicalPaperID)
			}
			merged, err := s.consolidateDuplicateTx(tx, operation.CandidatePaperID, operation.CanonicalPaperID, now)
			if err != nil {
				return result, err
			}
			if !merged {
				result.Skipped++
				continue
			}
			result.DeletedDuplicates++
		case CleanupOperationClearDOI:
			if err := s.clearPaperDOITx(tx, operation.CandidatePaperID); err != nil {
				return result, fmt.Errorf("clear DOI for %s: %w", paperRecordLabel(*candidate), err)
			}
			result.RepairedDOI++
		default:
			return result, fmt.Errorf("unsupported cleanup operation: %s", operation.Kind)
		}
	}
	if err := tx.Commit(); err != nil {
		return result, fmt.Errorf("commit cleanup transaction: %w", err)
	}
	return result, nil
}

// ConsolidateDuplicatePapers 把 candidate 行并入 canonical 行：引用、内容与身份
// 键都转移到幸存行，然后删掉候选行。清理队列只处理未分类候选，而历史遗留的重复
// 行常常两边都已分类，因此这里不检查候选行的分类状态，供一次性数据修复使用。
func (s *Store) ConsolidateDuplicatePapers(ctx context.Context, candidateID int64, canonicalID int64, now time.Time) error {
	if candidateID <= 0 || canonicalID <= 0 || candidateID == canonicalID {
		return fmt.Errorf("invalid duplicate consolidation: candidate %d canonical %d", candidateID, canonicalID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin duplicate consolidation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	merged, err := s.consolidateDuplicateTx(tx, candidateID, canonicalID, now)
	if err != nil {
		return err
	}
	if !merged {
		return fmt.Errorf("duplicate consolidation found no row for candidate %d or canonical %d", candidateID, canonicalID)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit duplicate consolidation: %w", err)
	}
	return nil
}

// consolidateDuplicateTx 在调用方的写事务里完成一次重复行合并，返回是否真的合并
// 了一行：任一侧不存在时返回 false，由调用方决定跳过还是报错。
func (s *Store) consolidateDuplicateTx(tx *sql.Tx, candidateID int64, canonicalID int64, now time.Time) (bool, error) {
	candidate, err := s.paperByIDTx(tx, candidateID)
	if err != nil {
		return false, err
	}
	if candidate == nil {
		return false, nil
	}
	canonical, err := s.paperByIDTx(tx, canonicalID)
	if err != nil {
		return false, fmt.Errorf("read canonical paper %d while cleaning %s: %w", canonicalID, paperRecordLabel(*candidate), err)
	}
	if canonical == nil {
		return false, nil
	}
	// 重复行的来源要在删除前读出来，它决定 DOI 是否能交给幸存行。
	candidateKey, err := s.storedPaperKeyTx(tx, candidateID)
	if err != nil {
		return false, fmt.Errorf("read stored key for %s: %w", paperRecordLabel(*candidate), err)
	}
	if err := s.repointPaperReferencesTx(tx, candidateID, canonicalID); err != nil {
		return false, fmt.Errorf("move references from %s to %s: %w", paperRecordLabel(*candidate), paperRecordLabel(*canonical), err)
	}
	// 清理队列的候选行本来就没有分类，这里的转移是给"两边都已分类"的历史重复行
	// 用的：分类按 classified_at 取最新，全部搬到幸存行不会丢历史也不会串味。
	if len(s.classificationColumns) > 0 {
		if _, err := tx.Exec(`UPDATE classifications SET paper_id = ? WHERE paper_id = ?`, canonicalID, candidateID); err != nil {
			return false, fmt.Errorf("repoint classifications from %s: %w", paperRecordLabel(*candidate), err)
		}
	}
	if err := s.markCleanupReviewsDeletedTx(tx, candidateID, now); err != nil {
		return false, fmt.Errorf("close reviews for %s: %w", paperRecordLabel(*candidate), err)
	}
	// 先删掉重复行再合并：paper_key 是 UNIQUE，幸存行只有在重复行让出 doi: 键
	// 之后才能接管它。合并本身只读内存里的重复行快照，删除不影响它写入的内容。
	if _, err := tx.Exec(`DELETE FROM papers WHERE id = ?`, candidateID); err != nil {
		return false, fmt.Errorf("delete duplicate %s: %w", paperRecordLabel(*candidate), err)
	}
	if err := s.mergeDuplicatePaperTx(tx, *canonical, *candidate, candidateKey, now); err != nil {
		return false, fmt.Errorf("merge %s into %s: %w", paperRecordLabel(*candidate), paperRecordLabel(*canonical), err)
	}
	return true, nil
}

// ApplyCleanupReviewDecision applies one human decision transactionally and
// leaves the review row as an audit record. Keep/clear-DOI decisions leave the
// paper without a classification for the next cleanup batch.
func (s *Store) ApplyCleanupReviewDecision(ctx context.Context, reviewID int64, decision string, now time.Time) (CleanupDecisionResult, error) {
	result := CleanupDecisionResult{ReviewID: reviewID, Decision: decision}
	if ctx == nil {
		ctx = context.Background()
	}
	if decision != CleanupDecisionKeep && decision != CleanupDecisionDelete && decision != CleanupDecisionDeleteMatch && decision != CleanupDecisionClearDOI && decision != CleanupDecisionClearMatchDOI {
		return result, fmt.Errorf("unsupported cleanup review decision: %s", decision)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, fmt.Errorf("begin cleanup review transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var candidateID int64
	var matchedID sql.NullInt64
	var matchType string
	var state string
	err = tx.QueryRow(`
		SELECT candidate_paper_id, matched_paper_id, match_type, state
		FROM cleanup_reviews WHERE id = ?
	`, reviewID).Scan(&candidateID, &matchedID, &matchType, &state)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || isMissingSQLiteTable(err) {
			return result, ErrCleanupReviewNotFound
		}
		return result, fmt.Errorf("read cleanup review %d: %w", reviewID, err)
	}
	if state != CleanupReviewStatePending && state != CleanupReviewStateDeferred {
		return result, ErrCleanupReviewConflict
	}
	switch matchType {
	case CleanupReviewMatchTitle:
		if decision != CleanupDecisionKeep && decision != CleanupDecisionDelete && decision != CleanupDecisionDeleteMatch {
			return result, fmt.Errorf("title duplicate reviews only support keep, delete, or delete_match")
		}
	case CleanupReviewMatchDOIConflict:
		if decision != CleanupDecisionKeep && decision != CleanupDecisionClearDOI && decision != CleanupDecisionClearMatchDOI {
			return result, fmt.Errorf("DOI conflict reviews only support keep, clear_doi, or clear_match_doi")
		}
	case CleanupReviewMatchDOIUnclear:
		if decision != CleanupDecisionKeep && decision != CleanupDecisionClearDOI {
			return result, fmt.Errorf("uncertain DOI reviews only support keep or clear_doi")
		}
	}
	candidate, err := s.paperByIDTx(tx, candidateID)
	if err != nil {
		return result, err
	}
	if candidate == nil {
		return result, ErrCleanupReviewNotFound
	}
	if s.paperHasClassificationTx(tx, candidateID) {
		return result, fmt.Errorf("%s is already classified", paperRecordLabel(*candidate))
	}
	result.PaperID = candidateID

	nextState := CleanupReviewStateKept
	switch decision {
	case CleanupDecisionDelete:
		nextState = CleanupReviewStateDeleted
	case CleanupDecisionDeleteMatch:
		nextState = CleanupReviewStateKept
	case CleanupDecisionClearDOI:
		nextState = CleanupReviewStateDOIClear
	case CleanupDecisionClearMatchDOI:
		nextState = CleanupReviewStateDOIClear
	}
	// Stamp the decision first: the deletion cascade below closes every pending
	// review that references the deleted paper, including this row when the
	// deleted side is its matched paper, and must not overwrite the decision.
	if _, err := tx.Exec(`
		UPDATE cleanup_reviews
		SET state = ?, decision = ?, decided_at = ?
		WHERE id = ? AND state IN (?, ?)
	`, nextState, decision, now.UTC().Format(time.RFC3339Nano), reviewID, CleanupReviewStatePending, CleanupReviewStateDeferred); err != nil {
		return result, fmt.Errorf("record cleanup review decision: %w", err)
	}

	switch decision {
	case CleanupDecisionDelete, CleanupDecisionDeleteMatch:
		if !matchedID.Valid || matchedID.Int64 <= 0 || matchedID.Int64 == candidateID {
			return result, fmt.Errorf("cleanup review %d has no matched paper to retain", reviewID)
		}
		matched, err := s.paperByIDTx(tx, matchedID.Int64)
		if err != nil {
			return result, err
		}
		if matched == nil {
			return result, ErrCleanupReviewNotFound
		}
		canonicalID := matchedID.Int64
		duplicateID := candidateID
		canonical := *matched
		duplicate := *candidate
		if decision == CleanupDecisionDeleteMatch {
			canonicalID = candidateID
			duplicateID = matchedID.Int64
			canonical = *candidate
			duplicate = *matched
		}
		if err := s.repointPaperReferencesTx(tx, duplicateID, canonicalID); err != nil {
			return result, fmt.Errorf("move references from %s to %s: %w", paperRecordLabel(duplicate), paperRecordLabel(canonical), err)
		}
		if decision == CleanupDecisionDeleteMatch {
			if err := s.deletePaperClassificationsTx(tx, duplicateID); err != nil {
				return result, fmt.Errorf("delete classifications for %s: %w", paperRecordLabel(duplicate), err)
			}
		}
		if err := s.markCleanupReviewsDeletedTx(tx, duplicateID, now); err != nil {
			return result, fmt.Errorf("close reviews for %s: %w", paperRecordLabel(duplicate), err)
		}
		duplicateKey, err := s.storedPaperKeyTx(tx, duplicateID)
		if err != nil {
			return result, fmt.Errorf("read stored key for %s: %w", paperRecordLabel(duplicate), err)
		}
		// 与确定性删除同理：先让出纸键，幸存行才能接管重复行的 doi: 键。
		if _, err := tx.Exec(`DELETE FROM papers WHERE id = ?`, duplicateID); err != nil {
			return result, fmt.Errorf("delete reviewed duplicate %s: %w", paperRecordLabel(duplicate), err)
		}
		if err := s.mergeDuplicatePaperTx(tx, canonical, duplicate, duplicateKey, now); err != nil {
			return result, fmt.Errorf("merge %s into %s: %w", paperRecordLabel(duplicate), paperRecordLabel(canonical), err)
		}
		result.Deleted = true
		result.DeletedPaperID = duplicateID
	case CleanupDecisionClearDOI:
		if err := s.clearPaperDOITx(tx, candidateID); err != nil {
			return result, fmt.Errorf("clear DOI for %s: %w", paperRecordLabel(*candidate), err)
		}
		result.DOICleared = true
	case CleanupDecisionClearMatchDOI:
		if !matchedID.Valid || matchedID.Int64 <= 0 || matchedID.Int64 == candidateID {
			return result, fmt.Errorf("cleanup review %d has no matched paper whose DOI can be cleared", reviewID)
		}
		matched, err := s.paperByIDTx(tx, matchedID.Int64)
		if err != nil {
			return result, fmt.Errorf("read matched paper %d for cleanup of %s: %w", matchedID.Int64, paperRecordLabel(*candidate), err)
		}
		if matched == nil {
			return result, ErrCleanupReviewNotFound
		}
		if err := s.clearPaperDOITx(tx, matchedID.Int64); err != nil {
			return result, fmt.Errorf("clear DOI for %s: %w", paperRecordLabel(*matched), err)
		}
		result.DOICleared = true
	}

	if err := tx.Commit(); err != nil {
		return result, fmt.Errorf("commit cleanup review transaction: %w", err)
	}
	return result, nil
}

// BackupTo creates a consistent SQLite snapshot before a cleanup mutation.
// VACUUM INTO includes WAL state and refuses to overwrite an existing file.
func (s *Store) BackupTo(path string) error {
	return s.BackupToContext(context.Background(), path)
}

func (s *Store) BackupToContext(ctx context.Context, path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "." || clean == "" {
		return fmt.Errorf("backup path cannot be blank")
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	if _, err := os.Stat(clean); err == nil {
		return fmt.Errorf("backup file already exists: %s", clean)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check backup path: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, clean); err != nil {
		return fmt.Errorf("backup sqlite database: %w", err)
	}
	return nil
}

func (s *Store) cleanupPaperSelectSQL() string {
	return fmt.Sprintf(`
		SELECT id, source_url, feed_title, title, url, doi, journal, authors_json, abstract,
			%s AS abstract_source, published_date, first_seen_at, %s AS read_at, raw_json
		FROM papers
		ORDER BY first_seen_at DESC, id DESC
	`, s.columnExpr(s.paperColumns, "abstract_source", quote(abstractSourceNone)), s.columnExpr(s.paperColumns, "read_at", "NULL"))
}

func (s *Store) paperByIDTx(tx *sql.Tx, paperID int64) (*Paper, error) {
	row := tx.QueryRow(fmt.Sprintf(`
		SELECT id, source_url, feed_title, title, url, doi, journal, authors_json, abstract,
			%s AS abstract_source, published_date, first_seen_at, %s AS read_at, raw_json
		FROM papers WHERE id = ?
	`, s.columnExpr(s.paperColumns, "abstract_source", quote(abstractSourceNone)), s.columnExpr(s.paperColumns, "read_at", "NULL")), paperID)
	base, err := scanPaperRow(row)
	if err != nil {
		if strings.Contains(err.Error(), "sql: no rows in result set") || errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("query paper %d in cleanup transaction: %w", paperID, err)
	}
	paper, err := paperFromPaperRow(base)
	if err != nil {
		return nil, err
	}
	return &paper, nil
}

func (s *Store) paperHasClassificationTx(tx *sql.Tx, paperID int64) bool {
	if len(s.classificationColumns) == 0 {
		return false
	}
	var exists int
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM classifications WHERE paper_id = ?)`, paperID).Scan(&exists); err != nil {
		return true
	}
	return exists != 0
}

func (s *Store) deletePaperClassificationsTx(tx *sql.Tx, paperID int64) error {
	if len(s.classificationColumns) == 0 {
		return nil
	}
	if _, err := tx.Exec(`DELETE FROM classifications WHERE paper_id = ?`, paperID); err != nil {
		return fmt.Errorf("delete classifications for paper %d: %w", paperID, err)
	}
	return nil
}

func mergeDuplicatePaperContent(existing Paper, duplicate Paper, adoptDOI bool) Paper {
	result := existing
	if result.FeedTitle == nil && duplicate.FeedTitle != nil {
		value := *duplicate.FeedTitle
		result.FeedTitle = &value
	}
	if result.Journal == nil && duplicate.Journal != nil {
		value := *duplicate.Journal
		result.Journal = &value
	}
	if len(result.Authors) == 0 && len(duplicate.Authors) > 0 {
		result.Authors = append([]string{}, duplicate.Authors...)
	}
	if !paperHasAbstractContent(result) && paperHasAbstractContent(duplicate) {
		result.Abstract = duplicate.Abstract
		result.AbstractHTML = duplicate.AbstractHTML
		result.AbstractImages = append([]AbstractImage{}, duplicate.AbstractImages...)
		result.AbstractSource = duplicate.AbstractSource
	}
	if result.PublishedDate == nil && duplicate.PublishedDate != nil {
		value := *duplicate.PublishedDate
		result.PublishedDate = &value
	}
	if result.ReadAt == nil && duplicate.ReadAt != nil {
		value := *duplicate.ReadAt
		result.ReadAt = &value
	}
	if adoptDOI && result.DOI == nil && duplicate.DOI != nil {
		value := *duplicate.DOI
		result.DOI = &value
	}
	if result.Raw == nil {
		result.Raw = map[string]any{}
	}
	for key, value := range duplicate.Raw {
		if _, exists := result.Raw[key]; !exists {
			result.Raw[key] = value
		}
	}
	return result
}

// adoptDuplicateDOI 判断被删重复行的 DOI 能否交给幸存行。ingest 的 paper_key
// 是 DOI 优先的，所以 doi: 前缀说明这个 DOI 是随 feed 条目一起入库的，未来的
// ingest 也会按这个键找行，必须接管；url:/title: 前缀说明入库时没有 DOI，当前
// 的 DOI 是 enrichment 后续按标题搜索补上的猜测值，交给幸存行只会把猜测值
// 栽到它头上，因此不接管——这类行对应的 feed 条目本来就不带 DOI，未来 ingest
// 会按 URL 键命中幸存行，不接管同样不会重建重复。
func adoptDuplicateDOI(duplicateKey string) bool {
	return strings.HasPrefix(duplicateKey, "doi:")
}

// adoptDuplicateKeyTx 把幸存行的 paper_key 提升到更强的 identity（DOI 优先）。
// 两条行是同一篇论文的重复，被删掉的那条可能正持有 doi: 键；canonical 若停在
// url: 键上，下一次 ingest 会按 doi: 键查不到任何行而重新插入一条重复记录，
// 使重复与随之而来的 DOI 修复冲突反复出现。键被其他行占用时保持原键不变。
func (s *Store) adoptDuplicateKeyTx(tx *sql.Tx, canonicalID int64, duplicateID int64, merged Paper) (string, bool, error) {
	if !s.paperColumns["paper_key"] {
		return "", false, nil
	}
	desired := paperKey(merged)
	storedKey, err := s.storedPaperKeyTx(tx, canonicalID)
	if err != nil {
		return "", false, err
	}
	if storedKey == "" || desired == storedKey {
		return "", false, nil
	}
	var takenBy int64
	err = tx.QueryRow(`SELECT id FROM papers WHERE paper_key = ? AND id <> ? AND id <> ? LIMIT 1`, desired, canonicalID, duplicateID).Scan(&takenBy)
	if err == nil {
		return "", false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) && !strings.Contains(err.Error(), "sql: no rows in result set") {
		return "", false, fmt.Errorf("check paper key for %d: %w", canonicalID, err)
	}
	return desired, true, nil
}

// storedPaperKeyTx 读取一行的 paper_key；行不存在时返回空串。
func (s *Store) storedPaperKeyTx(tx *sql.Tx, paperID int64) (string, error) {
	if !s.paperColumns["paper_key"] {
		return "", nil
	}
	var key string
	err := tx.QueryRow(`SELECT paper_key FROM papers WHERE id = ?`, paperID).Scan(&key)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "sql: no rows in result set") {
			return "", nil
		}
		return "", fmt.Errorf("read paper key for %d: %w", paperID, err)
	}
	return key, nil
}

func (s *Store) mergeDuplicatePaperTx(tx *sql.Tx, canonical Paper, duplicate Paper, duplicateKey string, now time.Time) error {
	merged := mergeDuplicatePaperContent(canonical, duplicate, adoptDuplicateDOI(duplicateKey))
	rawJSON, authorsJSON, err := encodeStoredPaper(merged)
	if err != nil {
		return err
	}
	assignments := []string{
		"source_url = ?", "feed_title = ?", "title = ?", "url = ?", "doi = ?", "journal = ?",
		"authors_json = ?", "abstract = ?", "raw_json = ?",
	}
	args := []any{merged.SourceURL, merged.FeedTitle, merged.Title, merged.URL, merged.DOI, merged.Journal, authorsJSON, merged.Abstract, rawJSON}
	if s.paperColumns["abstract_source"] {
		assignments = append(assignments, "abstract_source = ?")
		args = append(args, normalizeAbstractSource(merged.AbstractSource))
	}
	if s.paperColumns["published_date"] {
		assignments = append(assignments, "published_date = ?")
		args = append(args, merged.PublishedDate)
	}
	if s.paperColumns["read_at"] {
		assignments = append(assignments, "read_at = ?")
		args = append(args, formatNullableTime(merged.ReadAt))
	}
	if s.paperColumns["last_checked_at"] {
		assignments = append(assignments, "last_checked_at = ?")
		args = append(args, now.UTC().Format(time.RFC3339Nano))
	}
	if key, ok, err := s.adoptDuplicateKeyTx(tx, canonical.ID, duplicate.ID, merged); err != nil {
		return err
	} else if ok {
		assignments = append(assignments, "paper_key = ?")
		args = append(args, key)
	}
	args = append(args, canonical.ID)
	if _, err := tx.Exec(fmt.Sprintf(`UPDATE papers SET %s WHERE id = ?`, strings.Join(assignments, ", ")), args...); err != nil {
		return fmt.Errorf("merge duplicate paper %d into %d: %w", duplicate.ID, canonical.ID, err)
	}
	return nil
}

func (s *Store) clearPaperDOITx(tx *sql.Tx, paperID int64) error {
	var urlValue, title string
	if err := tx.QueryRow(`SELECT url, title FROM papers WHERE id = ?`, paperID).Scan(&urlValue, &title); err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "sql: no rows in result set") {
			return ErrPaperNotFound
		}
		return fmt.Errorf("read paper %d before clearing DOI: %w", paperID, err)
	}
	if !s.paperColumns["paper_key"] {
		if _, err := tx.Exec(`UPDATE papers SET doi = NULL WHERE id = ?`, paperID); err != nil {
			return fmt.Errorf("clear paper doi %d: %w", paperID, err)
		}
		return nil
	}
	key := paperKey(Paper{Title: title, URL: urlValue})
	var collisionID int64
	var collisionTitle, collisionURL string
	err := tx.QueryRow(`SELECT id, title, url FROM papers WHERE paper_key = ? AND id <> ? LIMIT 1`, key, paperID).Scan(&collisionID, &collisionTitle, &collisionURL)
	if err == nil {
		return fmt.Errorf("%w: %s conflicts with %s", ErrCleanupKeyCollision,
			paperRecordLabel(Paper{ID: paperID, Title: title, URL: urlValue}),
			paperRecordLabel(Paper{ID: collisionID, Title: collisionTitle, URL: collisionURL}))
	}
	if !errors.Is(err, sql.ErrNoRows) && !strings.Contains(err.Error(), "sql: no rows in result set") {
		return fmt.Errorf("check paper key collision for %d: %w", paperID, err)
	}
	if _, err := tx.Exec(`UPDATE papers SET doi = NULL, paper_key = ? WHERE id = ?`, key, paperID); err != nil {
		return fmt.Errorf("clear paper doi and repair key %d: %w", paperID, err)
	}
	return nil
}

func paperRecordLabel(paper Paper) string {
	title := strings.TrimSpace(paper.Title)
	if title == "" {
		title = "(untitled)"
	}
	url := strings.TrimSpace(paper.URL)
	if url == "" {
		url = "(RSS URL unavailable)"
	}
	return fmt.Sprintf("paper %d, title %q, RSS article URL %s", paper.ID, title, url)
}

func (s *Store) repointPaperReferencesTx(tx *sql.Tx, fromID int64, toID int64) error {
	if len(s.feedbackColumns) > 0 {
		if _, err := tx.Exec(`UPDATE feedback SET paper_id = ? WHERE paper_id = ?`, toID, fromID); err != nil {
			return fmt.Errorf("repoint feedback from paper %d: %w", fromID, err)
		}
	}
	if err := s.mergeZoteroReferencesTx(tx, fromID, toID); err != nil {
		return err
	}
	return nil
}

// markCleanupReviewsDeletedTx closes every pending review that references the
// deleted paper, as candidate or as matched. Reviews whose matched paper is
// gone would render without any actionable decision in the UI and would pause
// bulk classification forever, so the next scan rebuilds them against a
// surviving paper instead.
func (s *Store) markCleanupReviewsDeletedTx(tx *sql.Tx, paperID int64, now time.Time) error {
	_, err := tx.Exec(`
		UPDATE cleanup_reviews
		SET state = ?, decision = ?, decided_at = ?
		WHERE (candidate_paper_id = ? OR matched_paper_id = ?) AND state IN (?, ?)
	`, CleanupReviewStateDeleted, CleanupDecisionDelete, now.UTC().Format(time.RFC3339Nano), paperID, paperID, CleanupReviewStatePending, CleanupReviewStateDeferred)
	if err != nil && !isMissingSQLiteTable(err) {
		return fmt.Errorf("close cleanup reviews for deleted paper %d: %w", paperID, err)
	}
	return nil
}

type cleanupZoteroRow struct {
	State       sql.NullString
	ItemKey     sql.NullString
	Error       sql.NullString
	AttemptedAt sql.NullString
	SavedAt     sql.NullString
}

func (s *Store) queryZoteroRowTx(tx *sql.Tx, paperID int64) (*cleanupZoteroRow, error) {
	if len(s.zoteroColumns) == 0 {
		return nil, nil
	}
	row := tx.QueryRow(fmt.Sprintf(`
		SELECT %s, %s, %s, %s, %s
		FROM zotero_saves WHERE paper_id = ?
	`, s.columnExpr(s.zoteroColumns, "state", "NULL"), s.columnExpr(s.zoteroColumns, "item_key", "NULL"), s.columnExpr(s.zoteroColumns, "error_message", "NULL"), s.columnExpr(s.zoteroColumns, "attempted_at", "NULL"), s.columnExpr(s.zoteroColumns, "saved_at", "NULL")), paperID)
	var item cleanupZoteroRow
	if err := row.Scan(&item.State, &item.ItemKey, &item.Error, &item.AttemptedAt, &item.SavedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "sql: no rows in result set") {
			return nil, nil
		}
		return nil, fmt.Errorf("query zotero status for paper %d during cleanup: %w", paperID, err)
	}
	return &item, nil
}

func (s *Store) mergeZoteroReferencesTx(tx *sql.Tx, fromID int64, toID int64) error {
	from, err := s.queryZoteroRowTx(tx, fromID)
	if err != nil || from == nil {
		return err
	}
	to, err := s.queryZoteroRowTx(tx, toID)
	if err != nil {
		return err
	}
	if to == nil {
		if _, err := tx.Exec(`UPDATE zotero_saves SET paper_id = ? WHERE paper_id = ?`, toID, fromID); err != nil {
			return fmt.Errorf("repoint Zotero status from paper %d: %w", fromID, err)
		}
		return nil
	}
	if cleanupZoteroRowShouldReplace(*to, *from) {
		assignments := []string{"paper_id = ?"}
		args := []any{toID}
		for _, field := range []struct {
			name  string
			value any
		}{
			{"state", nullableAny(from.State)}, {"item_key", nullableAny(from.ItemKey)}, {"error_message", nullableAny(from.Error)},
			{"attempted_at", nullableAny(from.AttemptedAt)}, {"saved_at", nullableAny(from.SavedAt)},
		} {
			if s.zoteroColumns[field.name] {
				assignments = append(assignments, field.name+" = ?")
				args = append(args, field.value)
			}
		}
		args = append(args, toID)
		if _, err := tx.Exec(fmt.Sprintf(`UPDATE zotero_saves SET %s WHERE paper_id = ?`, strings.Join(assignments, ", ")), args...); err != nil {
			return fmt.Errorf("merge Zotero status into paper %d: %w", toID, err)
		}
	}
	if _, err := tx.Exec(`DELETE FROM zotero_saves WHERE paper_id = ?`, fromID); err != nil {
		return fmt.Errorf("delete duplicate Zotero status for paper %d: %w", fromID, err)
	}
	return nil
}

func cleanupZoteroRowShouldReplace(existing cleanupZoteroRow, incoming cleanupZoteroRow) bool {
	if incoming.State.Valid && incoming.State.String == zoteroStateSaved && (!existing.State.Valid || existing.State.String != zoteroStateSaved) {
		return true
	}
	if !incoming.AttemptedAt.Valid {
		return false
	}
	if !existing.AttemptedAt.Valid {
		return true
	}
	return incoming.AttemptedAt.String > existing.AttemptedAt.String
}

func nullableAny(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}

func isMissingSQLiteTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}
