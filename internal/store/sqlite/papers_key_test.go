package sqlite

import (
	"path/filepath"
	"testing"
	"time"
)

// 回归背景：enrichment 补 DOI 后按内容重算 paper_key，会把同一篇文章插成
// 新行；分类结果仍挂在旧行上，新行永远处于未分类状态。
func TestUpsertPaperWithKeyKeepsOriginalRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	s, err := OpenOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()

	paper := Paper{Title: "Cell paper", URL: "https://example.com/article", SourceURL: "https://example.com/rss"}
	id, isNew, err := s.UpsertPaper(paper, now)
	if err != nil {
		t.Fatal(err)
	}
	if !isNew {
		t.Fatalf("expected first insert to be new")
	}

	storedKey, err := s.StoredPaperKey(id)
	if err != nil {
		t.Fatal(err)
	}
	if storedKey != "url:https://example.com/article" {
		t.Fatalf("unexpected stored key: %q", storedKey)
	}

	enriched := paper
	enriched.DOI = stringPtr("10.1000/valid")
	updatedID, isNew, err := s.UpsertPaperWithKey(enriched, storedKey, now)
	if err != nil {
		t.Fatal(err)
	}
	if updatedID != id || isNew {
		t.Fatalf("expected enrichment upsert to stay on row %d, got id %d isNew=%v", id, updatedID, isNew)
	}

	merged, err := s.PaperByID(id)
	if err != nil {
		t.Fatal(err)
	}
	if merged.DOI == nil || *merged.DOI != "10.1000/valid" {
		t.Fatalf("expected doi on original row, got %#v", merged.DOI)
	}

	reingestID, isNew, err := s.UpsertPaper(paper, now)
	if err != nil {
		t.Fatal(err)
	}
	if reingestID != id || isNew {
		t.Fatalf("expected re-ingest to reuse row %d, got id %d isNew=%v", id, reingestID, isNew)
	}

	if err := s.ClearPaperDOI(id); err != nil {
		t.Fatal(err)
	}
	cleared, err := s.PaperByID(id)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.DOI != nil {
		t.Fatalf("expected cleared doi, got %#v", cleared.DOI)
	}
	clearedKey, err := s.StoredPaperKey(id)
	if err != nil {
		t.Fatal(err)
	}
	if clearedKey != "url:https://example.com/article" {
		t.Fatalf("expected URL paper key after clearing DOI, got %q", clearedKey)
	}
}

// 回归背景（release 0.8.1）：DOI 被判错配清空后 paper_key 变成 url:，下一次
// 同步带着 DOI 回来时按 doi: 键查不到，会为同一篇论文插入第二行，而分类还挂在
// 旧行上。这里验证 DOI 键未命中时会回退到同 URL 的旧行并修正键。
func TestUpsertPaperAfterDOIClearReusesURLKeyedRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literature.sqlite")
	s, err := OpenOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()

	paper := Paper{
		Title:     "Structures of human ADAR2 reveal the effects of dsRNA helical defects",
		URL:       "https://academic.oup.com/nar/article/doi/10.1093/nar/gkag1260/9185587?rss=1",
		SourceURL: "https://academic.oup.com/nar/rss",
		DOI:       stringPtr("10.1093/nar/gkag1260"),
	}
	id, isNew, err := s.UpsertPaper(paper, now)
	if err != nil {
		t.Fatal(err)
	}
	if !isNew {
		t.Fatalf("expected first insert to be new")
	}
	if err := s.SaveClassification(id, Classification{Relevance: "direct", Confidence: 0.9, Reason: "keep"}, now); err != nil {
		t.Fatal(err)
	}

	// DOI 被判错配后清空：键回到 url:，这一行因此脱离了 DOI 键世界。
	if err := s.ClearPaperDOI(id); err != nil {
		t.Fatal(err)
	}

	// 下一次同步仍带着 feed 自带的 DOI 回来，必须并回同一行而不是插第二行。
	reingestID, isNew, err := s.UpsertPaper(paper, now)
	if err != nil {
		t.Fatal(err)
	}
	if reingestID != id || isNew {
		t.Fatalf("expected re-ingest to reuse row %d, got id %d isNew=%v", id, reingestID, isNew)
	}

	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM papers`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected a single row after DOI re-ingest, got %d", count)
	}

	repairedKey, err := s.StoredPaperKey(id)
	if err != nil {
		t.Fatal(err)
	}
	if repairedKey != "doi:10.1093/nar/gkag1260" {
		t.Fatalf("expected paper key to be repaired to the DOI key, got %q", repairedKey)
	}

	pending, err := s.PaperIDsNeedingClassification([]int64{id})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected the existing classification to survive the merge, pending=%v", pending)
	}
}
