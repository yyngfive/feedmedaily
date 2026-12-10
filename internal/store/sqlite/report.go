package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yyngfive/scirssagent/internal/journals"
	_ "modernc.org/sqlite"
)

const homePapersPerRelevance = 40

func (s *Store) BuildLatestReport(now time.Time) (Report, error) {
	return s.buildReport(context.Background(), now, false)
}

// BuildHomeReport returns a bounded first page with complete counts for the default reading filters.
func (s *Store) BuildHomeReport(ctx context.Context, now time.Time) (Report, error) {
	return s.buildReport(ctx, now, true)
}

func (s *Store) buildReport(ctx context.Context, now time.Time, home bool) (Report, error) {
	report := emptyReport(now.UTC())
	if home {
		report.Home = &ReportHome{PageSize: homePapersPerRelevance}
	}
	if len(s.paperColumns) == 0 || len(s.classificationColumns) == 0 {
		return report, nil
	}
	lastUpdatedAt, err := s.latestReportUpdatedAt()
	if err != nil {
		return Report{}, err
	}
	report.LastUpdatedAt = lastUpdatedAt
	if err := s.loadReportPapers(ctx, &report); err != nil {
		return Report{}, err
	}
	return report, nil
}

func (s *Store) latestReportUpdatedAt() (*time.Time, error) {
	if len(s.paperColumns) == 0 {
		return nil, nil
	}
	column := s.columnExpr(s.paperColumns, "last_checked_at", "first_seen_at")
	var raw sql.NullString
	if err := s.db.QueryRow(fmt.Sprintf(`SELECT MAX(%s) FROM papers`, column)).Scan(&raw); err != nil {
		return nil, fmt.Errorf("query latest report updated at: %w", err)
	}
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil, nil
	}
	parsed, err := parseTime(raw.String)
	if err != nil {
		return nil, fmt.Errorf("parse latest report updated at: %w", err)
	}
	return &parsed, nil
}

func (s *Store) loadReportPapers(ctx context.Context, report *Report) error {
	home := report.Home != nil
	var args []any
	if home {
		day, _ := time.ParseInLocation(time.DateOnly, report.ReportDate, time.Local)
		// Match the browser's inclusive local-midnight window across DST changes.
		cutoff := day.Add(-30 * 24 * time.Hour)
		if cutoff.Hour() != 0 || cutoff.Minute() != 0 {
			cutoff = cutoff.AddDate(0, 0, 1)
		}
		args = []any{cutoff.Format(time.DateOnly), report.ReportDate, homePapersPerRelevance}
	}
	rows, err := s.db.QueryContext(ctx, s.reportPapersQuery(home), args...)
	if err != nil {
		return fmt.Errorf("query report papers: %w", err)
	}
	defer rows.Close()

	var relevanceCount int
	var extraColumns []any
	if home {
		extraColumns = []any{&relevanceCount}
	}
	for rows.Next() {
		paper, err := scanReportPaper(rows, extraColumns...)
		if err != nil {
			return err
		}
		report.Papers = append(report.Papers, paper)
		if home {
			report.Totals[paper.Classification.Relevance] = relevanceCount
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate report papers: %w", err)
	}
	if !home {
		report.Totals = reportTotals(report.Papers)
		return nil
	}
	report.Totals["total"] = report.Totals["direct"] + report.Totals["indirect"] + report.Totals["unrelated"]
	report.Home.LibraryHasPapers = len(report.Papers) != 0
	if !report.Home.LibraryHasPapers {
		err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM classifications c JOIN papers p ON p.id = c.paper_id)").Scan(&report.Home.LibraryHasPapers)
		if err != nil {
			return fmt.Errorf("check for classified papers: %w", err)
		}
	}
	return nil
}

func (s *Store) reportPapersQuery(home bool) string {
	classificationCTE := `latest_classifications AS (
		SELECT paper_id, id,
			ROW_NUMBER() OVER (PARTITION BY paper_id ORDER BY classified_at DESC, id DESC) AS rn
		FROM classifications
	),`
	classificationJoin := `JOIN latest_classifications latest ON latest.paper_id = p.id AND latest.rn = 1
		JOIN classifications lc ON lc.id = latest.id`
	if s.hasLatestClassificationIndex {
		// Keep the paper index as the outer scan so SQLite can emit report rows in order.
		classificationCTE = ""
		classificationJoin = `CROSS JOIN classifications lc ON lc.id = (
			SELECT id FROM classifications
			WHERE paper_id = p.id
			ORDER BY classified_at DESC, id DESC
			LIMIT 1
		)`
	}
	latestFeedbackCTE := `
	latest_feedback AS (
		SELECT NULL AS paper_id, NULL AS corrected_relevance, NULL AS corrected_topic, NULL AS note,
			NULL AS created_at, NULL AS state, NULL AS used_in_prompt, NULL AS rn
		WHERE 0
	)`
	if len(s.feedbackColumns) > 0 {
		latestFeedbackCTE = fmt.Sprintf(`
	latest_feedback AS (
		SELECT paper_id, corrected_relevance, %s AS corrected_topic, note, created_at,
			%s AS state, %s AS used_in_prompt,
			ROW_NUMBER() OVER (PARTITION BY paper_id ORDER BY created_at DESC, id DESC) AS rn
		FROM feedback
		WHERE %s = %s
	)`,
			s.columnExpr(s.feedbackColumns, "corrected_topic", "NULL"),
			s.columnExpr(s.feedbackColumns, "state", quote(feedbackStateOpen)),
			s.columnExpr(s.feedbackColumns, "used_in_prompt", "0"),
			s.columnExpr(s.feedbackColumns, "state", quote(feedbackStateOpen)),
			quote(feedbackStateOpen),
		)
	}

	latestZoteroCTE := `
	latest_zotero AS (
		SELECT NULL AS paper_id, NULL AS state, NULL AS item_key, NULL AS error_message,
			NULL AS attempted_at, NULL AS saved_at, NULL AS rn
		WHERE 0
	)`
	if len(s.zoteroColumns) > 0 {
		latestZoteroCTE = fmt.Sprintf(`
	latest_zotero AS (
		SELECT paper_id, %s AS state, %s AS item_key, %s AS error_message,
			%s AS attempted_at, %s AS saved_at,
			ROW_NUMBER() OVER (
				PARTITION BY paper_id
				ORDER BY COALESCE(%s, ''), id DESC
			) AS rn
		FROM zotero_saves
	)`,
			s.columnExpr(s.zoteroColumns, "state", "NULL"),
			s.columnExpr(s.zoteroColumns, "item_key", "NULL"),
			s.columnExpr(s.zoteroColumns, "error_message", "NULL"),
			s.columnExpr(s.zoteroColumns, "attempted_at", "NULL"),
			s.columnExpr(s.zoteroColumns, "saved_at", "NULL"),
			s.columnExpr(s.zoteroColumns, "attempted_at", "NULL"),
		)
	}

	homeCTE, countsColumn, where := "", "", ""
	paperSource := "FROM papers p " + classificationJoin
	orderBy := "p.first_seen_at DESC, p.id DESC"
	if home {
		// Rank recent IDs before reading the heavy fields for the first cards.
		reviewDate := "COALESCE(p.published_date, substr(p.first_seen_at, 1, 10))"
		readAt := "NULL"
		if s.paperColumns["read_at"] {
			readAt = "p.read_at"
		}
		homeCTE = fmt.Sprintf(`,
		home_papers AS (
			SELECT p.id AS paper_id, lc.id AS classification_id,
				COUNT(*) OVER (PARTITION BY lc.relevance) AS relevance_count,
				ROW_NUMBER() OVER (
					PARTITION BY lc.relevance ORDER BY %s DESC, p.first_seen_at DESC, p.id DESC
				) AS row_number
			FROM papers p
			%s
			WHERE %s IS NULL AND %s BETWEEN ? AND ?
		)`, reviewDate, classificationJoin, readAt, reviewDate)
		paperSource = `FROM home_papers h
			JOIN papers p ON p.id = h.paper_id
			JOIN classifications lc ON lc.id = h.classification_id`
		countsColumn = ", h.relevance_count"
		where = "WHERE h.row_number <= ?"
	}
	return fmt.Sprintf(`
		WITH %s %s, %s %s
		SELECT
			p.id, p.source_url, p.feed_title, p.title, p.url, p.doi, p.journal, p.authors_json, p.abstract,
			%s AS abstract_source, p.published_date, p.first_seen_at, %s AS read_at, p.raw_json,
			lc.relevance, lc.confidence, lc.reason, lc.topic_tags_json, %s, lc.model, %s,
			lf.corrected_relevance, lf.corrected_topic, lf.note, lf.created_at, lf.state, lf.used_in_prompt,
			lz.state, lz.item_key, lz.error_message, lz.attempted_at, lz.saved_at %s
		%s
		LEFT JOIN latest_feedback lf ON lf.paper_id = p.id AND lf.rn = 1
		LEFT JOIN latest_zotero lz ON lz.paper_id = p.id AND lz.rn = 1
		%s
		ORDER BY %s
	`,
		classificationCTE,
		latestFeedbackCTE,
		latestZoteroCTE,
		homeCTE,
		s.columnExpr(s.paperColumns, "abstract_source", quote(abstractSourceNone)),
		s.columnExpr(s.paperColumns, "read_at", "NULL"),
		s.columnExpr(s.classificationColumns, "recommended_action", quote("scan")),
		s.columnExpr(s.classificationColumns, "translated_title_zh", "NULL"),
		countsColumn, paperSource, where, orderBy,
	)
}

func (s *Store) latestFeedbackStatus(paperID int64) (*FeedbackStatus, error) {
	if len(s.feedbackColumns) == 0 {
		return nil, nil
	}
	row := s.db.QueryRow(fmt.Sprintf(`
		SELECT corrected_relevance, %s AS corrected_topic, note, created_at, %s AS state, %s AS used_in_prompt
		FROM feedback
		WHERE paper_id = ? AND %s = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, s.columnExpr(s.feedbackColumns, "corrected_topic", "NULL"),
		s.columnExpr(s.feedbackColumns, "state", quote(feedbackStateOpen)),
		s.columnExpr(s.feedbackColumns, "used_in_prompt", "0"),
		s.columnExpr(s.feedbackColumns, "state", quote(feedbackStateOpen))), paperID, feedbackStateOpen)

	var correctedRelevance string
	var correctedTopic sql.NullString
	var note sql.NullString
	var createdAt string
	var state string
	var usedInPrompt int64
	err := row.Scan(&correctedRelevance, &correctedTopic, &note, &createdAt, &state, &usedInPrompt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("query latest feedback for paper %d: %w", paperID, err)
	}
	status, err := decodeFeedbackStatus(
		stringPtr(correctedRelevance),
		correctedTopic,
		note,
		stringPtr(createdAt),
		stringPtr(state),
		sql.NullInt64{Int64: usedInPrompt, Valid: true},
	)
	if err != nil {
		return nil, fmt.Errorf("parse feedback timestamp for paper %d: %w", paperID, err)
	}
	return status, nil
}

func buildReportPaper(base paperRow, classification Classification, feedbackStatus *FeedbackStatus, zoteroStatus *ZoteroStatus) (ReportPaper, error) {
	recordContext := paperRecordLabel(Paper{ID: base.ID, Title: base.Title, URL: base.URL})
	authors := []string{}
	if strings.TrimSpace(base.AuthorsJSON) != "" {
		if err := json.Unmarshal([]byte(base.AuthorsJSON), &authors); err != nil {
			return ReportPaper{}, fmt.Errorf("parse authors for %s: %w", recordContext, err)
		}
	}
	abstractHTML, abstractImages, err := parseReportRawPayload(base.RawJSON)
	if err != nil {
		return ReportPaper{}, fmt.Errorf("parse raw payload for %s: %w", recordContext, err)
	}
	identity := journals.Resolve(base.SourceURL, base.Journal, base.FeedTitle)
	return ReportPaper{
		JournalKey:     identity.Key,
		JournalDisplay: identity.Label,
		ID:             base.ID,
		SourceURL:      base.SourceURL,
		FeedTitle:      base.FeedTitle,
		Title:          base.Title,
		URL:            base.URL,
		DOI:            base.DOI,
		Journal:        base.Journal,
		Authors:        authors,
		Abstract:       base.Abstract,
		AbstractHTML:   abstractHTML,
		AbstractImages: abstractImages,
		AbstractSource: base.AbstractSource,
		PublishedDate:  base.PublishedDate,
		FirstSeenAt:    base.FirstSeenAt,
		ReadAt:         base.ReadAt,
		Raw:            map[string]any{},
		Classification: classification,
		SeenDate:       base.FirstSeenAt.Format("2006-01-02"),
		FeedbackStatus: feedbackStatus,
		ZoteroStatus:   zoteroStatus,
	}, nil
}

func scanReportPaper(scanner interface{ Scan(dest ...any) error }, extraColumns ...any) (ReportPaper, error) {
	var base paperRow
	var feedTitle sql.NullString
	var doi sql.NullString
	var journal sql.NullString
	var abstract sql.NullString
	var publishedDate sql.NullString
	var firstSeenAt string
	var readAt sql.NullString

	var relevance string
	var confidence float64
	var reason string
	var topicTagsJSON string
	var recommendedAction string
	var model string
	var translatedTitleZH sql.NullString

	var correctedRelevance sql.NullString
	var correctedTopic sql.NullString
	var feedbackNote sql.NullString
	var feedbackCreatedAt sql.NullString
	var feedbackState sql.NullString
	var feedbackUsedInPrompt sql.NullInt64

	var zoteroState sql.NullString
	var zoteroItemKey sql.NullString
	var zoteroErrorMessage sql.NullString
	var zoteroAttemptedAt sql.NullString
	var zoteroSavedAt sql.NullString

	columns := []any{
		&base.ID,
		&base.SourceURL,
		&feedTitle,
		&base.Title,
		&base.URL,
		&doi,
		&journal,
		&base.AuthorsJSON,
		&abstract,
		&base.AbstractSource,
		&publishedDate,
		&firstSeenAt,
		&readAt,
		&base.RawJSON,
		&relevance,
		&confidence,
		&reason,
		&topicTagsJSON,
		&recommendedAction,
		&model,
		&translatedTitleZH,
		&correctedRelevance,
		&correctedTopic,
		&feedbackNote,
		&feedbackCreatedAt,
		&feedbackState,
		&feedbackUsedInPrompt,
		&zoteroState,
		&zoteroItemKey,
		&zoteroErrorMessage,
		&zoteroAttemptedAt,
		&zoteroSavedAt,
	}
	if err := scanner.Scan(append(columns, extraColumns...)...); err != nil {
		return ReportPaper{}, fmt.Errorf("scan report paper row: %w", err)
	}
	recordContext := paperRecordLabel(Paper{ID: base.ID, Title: base.Title, URL: base.URL})

	parsedFirstSeenAt, err := parseTime(firstSeenAt)
	if err != nil {
		return ReportPaper{}, fmt.Errorf("parse paper first_seen_at: %w", err)
	}
	base.FeedTitle = nullableString(feedTitle)
	base.DOI = nullableString(doi)
	base.Journal = nullableString(journal)
	base.Abstract = nullableString(abstract)
	base.PublishedDate = nullableString(publishedDate)
	base.FirstSeenAt = parsedFirstSeenAt
	if base.AbstractSource == "" {
		base.AbstractSource = abstractSourceNone
	}
	if readAt.Valid {
		parsedReadAt, err := parseTime(readAt.String)
		if err != nil {
			return ReportPaper{}, fmt.Errorf("parse paper read_at: %w", err)
		}
		base.ReadAt = &parsedReadAt
	}

	classification, err := decodeClassification(relevance, confidence, reason, topicTagsJSON, recommendedAction, model, translatedTitleZH)
	if err != nil {
		return ReportPaper{}, fmt.Errorf("parse report classification for %s: %w", recordContext, err)
	}
	feedbackStatus, err := decodeFeedbackStatus(nullableString(correctedRelevance), correctedTopic, feedbackNote, nullableString(feedbackCreatedAt), nullableString(feedbackState), feedbackUsedInPrompt)
	if err != nil {
		return ReportPaper{}, fmt.Errorf("parse report feedback status for %s: %w", recordContext, err)
	}
	zoteroStatus, err := decodeZoteroStatus(zoteroState, zoteroItemKey, zoteroErrorMessage, zoteroAttemptedAt, zoteroSavedAt)
	if err != nil {
		return ReportPaper{}, fmt.Errorf("parse report zotero status for %s: %w", recordContext, err)
	}
	return buildReportPaper(base, *classification, feedbackStatus, zoteroStatus)
}

func parseReportRawPayload(rawJSON string) (*string, []AbstractImage, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return nil, []AbstractImage{}, nil
	}
	var payload struct {
		AbstractHTML   *string         `json:"_abstract_html"`
		AbstractImages []AbstractImage `json:"_abstract_images"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil {
		return nil, nil, err
	}
	if payload.AbstractImages == nil {
		payload.AbstractImages = []AbstractImage{}
	}
	return payload.AbstractHTML, payload.AbstractImages, nil
}

func reportTotals(papers []ReportPaper) map[string]int {
	totals := map[string]int{
		"total":     len(papers),
		"direct":    0,
		"indirect":  0,
		"unrelated": 0,
	}
	for _, paper := range papers {
		if _, ok := totals[paper.Classification.Relevance]; ok {
			totals[paper.Classification.Relevance]++
		}
	}
	return totals
}

func emptyReport(now time.Time) Report {
	return Report{
		GeneratedAt:   now,
		LastUpdatedAt: nil,
		ReportDate:    now.Format("2006-01-02"),
		Totals: map[string]int{
			"total":     0,
			"direct":    0,
			"indirect":  0,
			"unrelated": 0,
		},
		Papers: []ReportPaper{},
		Errors: []string{},
	}
}
