package sqlite

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestBuildHomeReportCapsCardsButKeepsDefaultFilterCounts(t *testing.T) {
	store, err := OpenOrCreate(filepath.Join(t.TempDir(), "literature.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Date(2026, 5, 16, 8, 0, 0, 0, time.UTC)
	home, err := store.BuildHomeReport(t.Context(), now)
	if err != nil || home.Home == nil || home.Home.LibraryHasPapers || len(home.Papers) != 0 {
		t.Fatalf("expected an empty library: home = %#v, err = %v", home, err)
	}
	addPaper := func(number int, publishedDate *string, readAt *time.Time, relevance string) int64 {
		t.Helper()
		id, _, err := store.UpsertPaper(Paper{
			SourceURL:     "https://example.com/rss",
			Title:         fmt.Sprintf("Paper %d", number),
			URL:           fmt.Sprintf("https://example.com/paper/%d", number),
			PublishedDate: publishedDate,
			ReadAt:        readAt,
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SaveClassification(id, Classification{Relevance: relevance, Model: "fixture"}, now); err != nil {
			t.Fatal(err)
		}
		return id
	}
	earlierDate := "2026-05-15"
	oldest := addPaper(0, &earlierDate, nil, "direct")
	for i := 1; i < homePapersPerRelevance; i++ {
		addPaper(i, &earlierDate, nil, "direct")
	}
	newest := addPaper(100, nil, nil, "direct")
	addPaper(101, &earlierDate, nil, "indirect")
	addPaper(102, &earlierDate, &now, "direct")
	oldDate, futureDate := "2026-04-01", "2026-05-17"
	addPaper(103, &oldDate, nil, "direct")
	addPaper(104, &futureDate, nil, "direct")

	home, err = store.BuildHomeReport(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if home.Home == nil || !home.Home.LibraryHasPapers || len(home.Papers) != homePapersPerRelevance+1 ||
		home.Totals["total"] != homePapersPerRelevance+2 || home.Totals["direct"] != homePapersPerRelevance+1 ||
		home.Totals["indirect"] != 1 || !slices.ContainsFunc(home.Papers, func(p ReportPaper) bool { return p.ID == newest }) ||
		slices.ContainsFunc(home.Papers, func(p ReportPaper) bool { return p.ID == oldest }) {
		t.Fatalf("unexpected home page: %d papers, totals %v, homepage %v", len(home.Papers), home.Totals, home.Home)
	}
	full, err := store.BuildLatestReport(now)
	if err != nil || full.Home != nil || len(full.Papers) != homePapersPerRelevance+5 {
		t.Fatalf("expected the full library: %d papers, err = %v", len(full.Papers), err)
	}
	home, err = store.BuildHomeReport(t.Context(), now.AddDate(0, 3, 0))
	if err != nil || home.Home == nil || !home.Home.LibraryHasPapers || len(home.Papers) != 0 {
		t.Fatalf("expected an empty view in a populated library: home = %#v, err = %v", home, err)
	}
}

func TestBuildLatestReportReturnsEmptyForUninitializedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	db := openSQLiteTestDB(t, path)
	execSQLite(t, db, `PRAGMA user_version = 0;`)
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	report, err := store.BuildLatestReport(time.Date(2026, 5, 16, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals["total"] != 0 || len(report.Papers) != 0 || len(report.Errors) != 0 {
		t.Fatalf("unexpected empty report: %#v", report)
	}
}

func TestBuildLatestReportIncludesFeedbackAndZoteroStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	db := openSQLiteTestDB(t, path)
	execSQLite(t, db, `
CREATE TABLE papers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source_url TEXT NOT NULL,
  feed_title TEXT,
  title TEXT NOT NULL,
  url TEXT NOT NULL,
  doi TEXT,
  journal TEXT,
  authors_json TEXT NOT NULL,
  abstract TEXT,
  abstract_source TEXT NOT NULL DEFAULT 'none',
  published_date TEXT,
  first_seen_at TEXT NOT NULL,
  read_at TEXT,
  raw_json TEXT NOT NULL
);
CREATE TABLE classifications (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL,
  relevance TEXT NOT NULL,
  confidence REAL NOT NULL,
  reason TEXT NOT NULL,
  topic_tags_json TEXT NOT NULL,
  recommended_action TEXT NOT NULL,
  model TEXT NOT NULL,
  translated_title_zh TEXT,
  classified_at TEXT NOT NULL
);
CREATE TABLE feedback (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL,
  original_relevance TEXT NOT NULL,
  corrected_relevance TEXT NOT NULL,
  note TEXT,
  state TEXT NOT NULL DEFAULT 'open',
  used_in_prompt INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE TABLE profile_proposals (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  summary TEXT NOT NULL,
  proposed_profile_json TEXT NOT NULL,
  rule_delta_json TEXT,
  source_feedback_ids_json TEXT NOT NULL,
  model TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT 'pending',
  created_at TEXT NOT NULL,
  applied_at TEXT,
  rejected_at TEXT,
  applied_version INTEGER
);
CREATE TABLE zotero_saves (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL UNIQUE,
  state TEXT NOT NULL,
  item_key TEXT,
  error_message TEXT,
  attempted_at TEXT NOT NULL,
  saved_at TEXT
);
`)
	execSQLite(t, db, `
INSERT INTO papers (
  id, source_url, feed_title, title, url, doi, journal, authors_json, abstract,
  abstract_source, published_date, first_seen_at, read_at, raw_json
) VALUES (
  1, 'https://example.com/rss', 'Example Feed', 'Fixture paper', 'https://example.com/paper',
  '10.1000/test', 'Example Journal', '["Alice","Bob"]', 'Abstract text.', 'rss', '2026-05-15',
  '2026-05-16T01:02:03Z', NULL,
  '{"_abstract_html":"<p>Abstract text.</p>","_abstract_images":[{"src":"https://example.com/figure.png","alt":"Figure"}],"source":"fixture"}'
);
INSERT INTO classifications (
  paper_id, relevance, confidence, reason, topic_tags_json, recommended_action, model, translated_title_zh, classified_at
) VALUES (
  1, 'indirect', 0.8, 'Fixture', '["rna_bio"]', 'scan', 'test-model', '测试标题', '2026-05-16T02:00:00Z'
);
INSERT INTO feedback (
  paper_id, original_relevance, corrected_relevance, note, state, used_in_prompt, created_at
) VALUES (
  1, 'indirect', 'direct', 'Should be direct.', 'open', 0, '2026-05-16T03:00:00Z'
);
INSERT INTO zotero_saves (
  paper_id, state, item_key, error_message, attempted_at, saved_at
) VALUES (
  1, 'saved', 'ITEM123', NULL, '2026-05-16T03:05:00Z', '2026-05-16T03:05:01Z'
);
`)
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	report, err := store.BuildLatestReport(time.Date(2026, 5, 16, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals["total"] != 1 || report.Totals["indirect"] != 1 {
		t.Fatalf("unexpected totals: %#v", report.Totals)
	}
	if report.LastUpdatedAt == nil || !report.LastUpdatedAt.Equal(time.Date(2026, 5, 16, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("unexpected last updated at: %#v", report.LastUpdatedAt)
	}
	paper := report.Papers[0]
	if paper.Title != "Fixture paper" || paper.Classification.TranslatedTitleZH == nil || *paper.Classification.TranslatedTitleZH != "测试标题" {
		t.Fatalf("unexpected paper payload: %#v", paper)
	}
	if paper.FeedbackStatus == nil || paper.FeedbackStatus.CorrectedRelevance == nil || *paper.FeedbackStatus.CorrectedRelevance != "direct" {
		t.Fatalf("unexpected feedback status: %#v", paper.FeedbackStatus)
	}
	if paper.ZoteroStatus == nil || !paper.ZoteroStatus.Saved {
		t.Fatalf("unexpected zotero status: %#v", paper.ZoteroStatus)
	}
	if paper.AbstractHTML == nil || *paper.AbstractHTML != "<p>Abstract text.</p>" || len(paper.AbstractImages) != 1 {
		t.Fatalf("unexpected abstract payload: %#v", paper)
	}
	if len(paper.Raw) != 0 {
		t.Fatalf("unexpected raw payload: %#v", paper.Raw)
	}
}

func TestBuildLatestReportLastUpdatedAtDoesNotDriftWithReadTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	store, err := OpenOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	seenAt := time.Date(2026, 5, 16, 1, 2, 3, 0, time.UTC)
	paper := Paper{
		SourceURL:      "https://example.com/rss",
		FeedTitle:      stringPtr("Feed"),
		Title:          "Stable timestamp paper",
		URL:            "https://example.com/paper",
		Authors:        []string{"Alice"},
		AbstractSource: "none",
	}
	paperID, _, err := store.UpsertPaper(paper, seenAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveClassification(paperID, Classification{
		Relevance:         "direct",
		Confidence:        0.9,
		TopicTags:         []string{"rna_bio"},
		Reason:            "Fixture",
		RecommendedAction: "read",
		Model:             "test-model",
	}, seenAt); err != nil {
		t.Fatal(err)
	}

	reportA, err := store.BuildLatestReport(time.Date(2026, 5, 20, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	reportB, err := store.BuildLatestReport(time.Date(2026, 5, 22, 9, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if reportA.LastUpdatedAt == nil || reportB.LastUpdatedAt == nil {
		t.Fatalf("missing last updated timestamps: %#v %#v", reportA.LastUpdatedAt, reportB.LastUpdatedAt)
	}
	if !reportA.LastUpdatedAt.Equal(seenAt) || !reportB.LastUpdatedAt.Equal(seenAt) {
		t.Fatalf("last updated timestamp drifted: %#v %#v", reportA.LastUpdatedAt, reportB.LastUpdatedAt)
	}
}

func TestBuildLatestReportUsesLatestClassificationAndOpenFeedback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	db := openSQLiteTestDB(t, path)
	execSQLite(t, db, `
CREATE TABLE papers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source_url TEXT NOT NULL,
  feed_title TEXT,
  title TEXT NOT NULL,
  url TEXT NOT NULL,
  doi TEXT,
  journal TEXT,
  authors_json TEXT NOT NULL,
  abstract TEXT,
  abstract_source TEXT NOT NULL DEFAULT 'none',
  published_date TEXT,
  first_seen_at TEXT NOT NULL,
  read_at TEXT,
  raw_json TEXT NOT NULL
);
CREATE TABLE classifications (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL,
  relevance TEXT NOT NULL,
  confidence REAL NOT NULL,
  reason TEXT NOT NULL,
  topic_tags_json TEXT NOT NULL,
  recommended_action TEXT NOT NULL,
  model TEXT NOT NULL,
  translated_title_zh TEXT,
  classified_at TEXT NOT NULL
);
CREATE TABLE feedback (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL,
  original_relevance TEXT NOT NULL,
  corrected_relevance TEXT NOT NULL,
  note TEXT,
  state TEXT NOT NULL DEFAULT 'open',
  used_in_prompt INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE TABLE zotero_saves (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL UNIQUE,
  state TEXT NOT NULL,
  item_key TEXT,
  error_message TEXT,
  attempted_at TEXT NOT NULL,
  saved_at TEXT
);
`)
	execSQLite(t, db, `
INSERT INTO papers (
  id, source_url, feed_title, title, url, doi, journal, authors_json, abstract,
  abstract_source, published_date, first_seen_at, read_at, raw_json
) VALUES (
  1, 'https://example.com/rss', 'Example Feed', 'Latest selection paper', 'https://example.com/latest',
  NULL, 'Example Journal', '["Alice"]', 'Abstract text.', 'rss', '2026-05-15',
  '2026-05-16T01:02:03Z', NULL,
  '{"_abstract_html":"<p>Abstract text.</p>","_abstract_images":[]}'
);
INSERT INTO classifications (
  id, paper_id, relevance, confidence, reason, topic_tags_json, recommended_action, model, translated_title_zh, classified_at
) VALUES
  (1, 1, 'indirect', 0.5, 'Older classification', '["old"]', 'scan', 'test-model', NULL, '2026-05-16T02:00:00Z'),
  (2, 1, 'unrelated', 0.7, 'Same timestamp, older row', '[]', 'scan', 'test-model', NULL, '2026-05-16T02:30:00Z'),
  (3, 1, 'direct', 0.9, 'Latest classification', '["new"]', 'read', 'test-model', '新标题', '2026-05-16T02:30:00Z'),
  (4, 1, 'indirect', 0.5, 'Newer row, older timestamp', '["old"]', 'scan', 'test-model', NULL, '2026-05-16T02:15:00Z');
INSERT INTO feedback (
  id, paper_id, original_relevance, corrected_relevance, note, state, used_in_prompt, created_at
) VALUES
  (1, 1, 'indirect', 'indirect', 'Older open feedback', 'open', 0, '2026-05-16T03:00:00Z'),
  (2, 1, 'direct', 'unrelated', 'Used feedback should be ignored', 'used', 1, '2026-05-16T03:30:00Z'),
  (3, 1, 'direct', 'direct', 'Latest open feedback', 'open', 0, '2026-05-16T04:00:00Z');
INSERT INTO zotero_saves (
  paper_id, state, item_key, error_message, attempted_at, saved_at
) VALUES (
  1, 'saved', 'ITEM123', NULL, '2026-05-16T05:00:00Z', '2026-05-16T05:00:01Z'
);
`)
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	report, err := store.BuildLatestReport(time.Date(2026, 5, 16, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals["total"] != 1 || report.Totals["direct"] != 1 {
		t.Fatalf("unexpected totals: %#v", report.Totals)
	}
	paper := report.Papers[0]
	if paper.Classification.Relevance != "direct" || paper.Classification.Reason != "Latest classification" {
		t.Fatalf("unexpected latest classification: %#v", paper.Classification)
	}
	if paper.Classification.TranslatedTitleZH == nil || *paper.Classification.TranslatedTitleZH != "新标题" {
		t.Fatalf("unexpected translated title: %#v", paper.Classification.TranslatedTitleZH)
	}
	if paper.FeedbackStatus == nil || paper.FeedbackStatus.CorrectedRelevance == nil || *paper.FeedbackStatus.CorrectedRelevance != "direct" {
		t.Fatalf("unexpected latest open feedback: %#v", paper.FeedbackStatus)
	}
	if paper.FeedbackStatus.Note == nil || *paper.FeedbackStatus.Note != "Latest open feedback" {
		t.Fatalf("unexpected feedback note: %#v", paper.FeedbackStatus)
	}
	if paper.FeedbackStatus.CorrectedTopic != nil {
		t.Fatalf("expected nil corrected topic for legacy feedback schema: %#v", paper.FeedbackStatus)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	indexed, err := OpenOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer indexed.Close()
	if !indexed.hasLatestClassificationIndex {
		t.Fatal("expected the migrated database to use the latest-classification index")
	}
	indexedReport, err := indexed.BuildLatestReport(report.GeneratedAt)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(indexedReport, report) {
		t.Fatalf("indexed report differs from the legacy report:\nindexed: %#v\nlegacy: %#v", indexedReport, report)
	}
}

func TestBuildLatestReportFeedbackStatusCarriesTopicCorrection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	db := openSQLiteTestDB(t, path)
	seedMutableFixture(t, db)
	db.Close()

	store, err := OpenOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Date(2026, 5, 16, 8, 0, 0, 0, time.UTC)
	if _, err := store.CreateFeedback(1, "direct", stringPointer("t-xna"), nil, now); err != nil {
		t.Fatal(err)
	}
	report, err := store.BuildLatestReport(now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Papers) != 1 {
		t.Fatalf("unexpected paper count: %d", len(report.Papers))
	}
	status := report.Papers[0].FeedbackStatus
	if status == nil || status.CorrectedTopic == nil || *status.CorrectedTopic != "t-xna" {
		t.Fatalf("expected corrected topic in feedback status: %#v", status)
	}

	// 最新一条 open feedback 为显式“无主题”时，状态携带哨兵 none。
	if _, err := store.CreateFeedback(1, "direct", stringPointer(TopicNoneID), nil, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	report, err = store.BuildLatestReport(now.Add(2 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	status = report.Papers[0].FeedbackStatus
	if status == nil || status.CorrectedTopic == nil || *status.CorrectedTopic != TopicNoneID {
		t.Fatalf("expected none sentinel in feedback status: %#v", status)
	}
}

func TestBuildLatestReportSupportsLegacySchemaWithoutFeedbackOrZoteroTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	db := openSQLiteTestDB(t, path)
	execSQLite(t, db, `
CREATE TABLE papers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source_url TEXT NOT NULL,
  feed_title TEXT,
  title TEXT NOT NULL,
  url TEXT NOT NULL,
  doi TEXT,
  journal TEXT,
  authors_json TEXT NOT NULL,
  abstract TEXT,
  published_date TEXT,
  first_seen_at TEXT NOT NULL,
  read_at TEXT,
  raw_json TEXT NOT NULL
);
CREATE TABLE classifications (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  paper_id INTEGER NOT NULL,
  relevance TEXT NOT NULL,
  confidence REAL NOT NULL,
  reason TEXT NOT NULL,
  topic_tags_json TEXT NOT NULL,
  model TEXT NOT NULL,
  classified_at TEXT NOT NULL
);
`)
	execSQLite(t, db, `
INSERT INTO papers (
  id, source_url, feed_title, title, url, doi, journal, authors_json, abstract, published_date, first_seen_at, read_at, raw_json
) VALUES (
  1, 'https://example.com/rss', NULL, 'Legacy report paper', 'https://example.com/legacy-report', NULL, NULL, '["Alice"]', 'Legacy abstract', NULL, '2026-05-16T01:00:00Z', NULL, '{}'
);
INSERT INTO classifications (
  id, paper_id, relevance, confidence, reason, topic_tags_json, model, classified_at
) VALUES (
  1, 1, 'indirect', 0.4, 'Legacy classification', '[]', 'legacy-model', '2026-05-16T02:00:00Z'
);
`)
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	report, err := store.BuildLatestReport(time.Date(2026, 5, 16, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Papers) != 1 || report.Totals["indirect"] != 1 {
		t.Fatalf("unexpected report payload: %#v", report)
	}
	paper := report.Papers[0]
	if paper.AbstractSource != "none" {
		t.Fatalf("unexpected abstract source fallback: %#v", paper.AbstractSource)
	}
	if paper.FeedbackStatus != nil {
		t.Fatalf("expected nil feedback status for missing feedback table: %#v", paper.FeedbackStatus)
	}
	if paper.ZoteroStatus != nil {
		t.Fatalf("expected nil zotero status for missing zotero table: %#v", paper.ZoteroStatus)
	}
	if paper.Classification.RecommendedAction != "scan" {
		t.Fatalf("unexpected recommended action fallback: %#v", paper.Classification)
	}
}
