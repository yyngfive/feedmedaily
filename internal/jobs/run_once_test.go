package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yyngfive/scirssagent/internal/config"
	"github.com/yyngfive/scirssagent/internal/feeds"
	"github.com/yyngfive/scirssagent/internal/profile"
	store "github.com/yyngfive/scirssagent/internal/store/sqlite"
)

func TestRunSyncBuildsSummaryWithoutDiskReportArtifacts(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	if err := os.MkdirAll(filepath.Dir(settings.ProfilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(settings.WebDistDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.ProfilePath, []byte(`{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[],"few_shots":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings.WebDistDir, "index.html"), []byte(`<html><head><link rel="stylesheet" href="./assets/app.css"></head><body><script type="module" src="./assets/app.js"></script></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(settings.WebDistDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings.WebDistDir, "assets", "app.css"), []byte(`body{color:black;}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings.WebDistDir, "assets", "app.js"), []byte(`console.log("ok")`), 0o644); err != nil {
		t.Fatal(err)
	}

	previousFetch := fetchAllFeedsFunc
	defer func() { fetchAllFeedsFunc = previousFetch }()
	fetchAllFeedsFunc = func(_ string, _ feeds.FetchOptions) (feeds.FetchResult, error) {
		return feeds.FetchResult{
			Papers: []store.Paper{
				{
					SourceURL:      "https://example.com/rss",
					Title:          "Go migrated paper",
					URL:            "https://example.com/paper-1",
					DOI:            testStringPtr("10.1000/sync"),
					Journal:        testStringPtr("Nature"),
					Abstract:       testStringPtr("Ready for classification."),
					AbstractSource: "openalex",
					Raw:            map[string]any{"guid": "abc"},
				},
			},
			Fetched: 1,
			Errors:  []string{},
		}, nil
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.95,\"reason\":\"Matches scope.\",\"recommended_action\":\"read\",\"translated_title_zh\":\"迁移论文\"}]}"}}]}`))
	}))
	defer server.Close()
	settings.ClassifierBaseURL = server.URL

	summary, err := RunSync(settings, RunOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Fetched != 1 || summary.Inserted != 1 || summary.Classified != 1 {
		t.Fatalf("unexpected summary: %#v", summary)
	}
	if _, err := os.Stat(filepath.Join(settings.ReportsDir, "data", "latest.json")); !os.IsNotExist(err) {
		t.Fatalf("expected no latest.json artifact, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(settings.ReportsDir, "latest", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("expected no static report artifact, got err=%v", err)
	}
}

func TestRunSyncCancellationKeepsCompletedBatchAndRerunSkipsIt(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	settings.ClassifierBatchSize = 2
	writeTestProfile(t, settings)
	stubFetchedPapers(t, 4)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	secondBatchStarted := make(chan struct{})
	var signalSecondBatch sync.Once
	var classifierCalls atomic.Int32
	firstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = classifierUserPrompt(t, r)
		if classifierCalls.Add(1) == 2 {
			signalSecondBatch.Do(func() { close(secondBatchStarted) })
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.9,\"reason\":\"Relevant.\",\"translated_title_zh\":\"论文一\"},{\"id\":\"2\",\"relevance\":\"indirect\",\"confidence\":0.8,\"reason\":\"Context.\",\"translated_title_zh\":\"论文二\"}]}"}}]}`))
	}))
	settings.ClassifierBaseURL = firstServer.URL

	result := make(chan error, 1)
	go func() {
		_, err := RunSync(settings, RunOptions{Context: ctx}, nil)
		result <- err
	}()
	select {
	case <-secondBatchStarted:
		cancel()
	case err := <-result:
		t.Fatalf("sync ended before the second classification batch: %v", err)
	case <-time.After(10 * time.Second):
		cancel()
		err := <-result
		t.Fatalf("second classification batch did not start; sync ended with %v", err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sync error = %v", err)
	}
	firstServer.Close()

	assertClassificationRowsByPaper(t, settings, map[int64]int{1: 1, 2: 1, 3: 0, 4: 0})

	secondServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userContent := classifierUserPrompt(t, r)
		if strings.Contains(userContent, "Paper 1") || strings.Contains(userContent, "Paper 2") {
			t.Fatalf("rerun sent an already classified paper: %s", userContent)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.9,\"reason\":\"Relevant.\",\"translated_title_zh\":\"论文三\"},{\"id\":\"2\",\"relevance\":\"indirect\",\"confidence\":0.8,\"reason\":\"Context.\",\"translated_title_zh\":\"论文四\"}]}"}}]}`))
	}))
	defer secondServer.Close()
	settings.ClassifierBaseURL = secondServer.URL

	summary, err := RunSync(settings, RunOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Classified != 2 {
		t.Fatalf("rerun classified = %d, want 2", summary.Classified)
	}
	assertClassificationRowsByPaper(t, settings, map[int64]int{1: 1, 2: 1, 3: 1, 4: 1})
}

func TestRunSyncDoesNotExpandProfileTaxonomyAndWritesTopicSentinel(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	if err := os.MkdirAll(filepath.Dir(settings.ProfilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.ProfilePath, []byte(`{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[{"id":"rna_bio","label":"RNA Bio"}],"few_shots":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	previousFetch := fetchAllFeedsFunc
	defer func() { fetchAllFeedsFunc = previousFetch }()
	fetchAllFeedsFunc = func(_ string, _ feeds.FetchOptions) (feeds.FetchResult, error) {
		return feeds.FetchResult{
			Papers: []store.Paper{
				{
					SourceURL:      "https://example.com/rss",
					Title:          "RNA CRISPR paper",
					URL:            "https://example.com/paper-1",
					Journal:        testStringPtr("Nature"),
					Abstract:       testStringPtr("RNA and CRISPR regulation."),
					AbstractSource: "rss",
					Raw:            map[string]any{"guid": "abc"},
				},
				{
					SourceURL:      "https://example.com/rss",
					Title:          "Gene regulation paper",
					URL:            "https://example.com/paper-2",
					Journal:        testStringPtr("Science"),
					Abstract:       testStringPtr("Gene regulation pathway."),
					AbstractSource: "rss",
					Raw:            map[string]any{"guid": "def"},
				},
			},
			Fetched: 2,
			Errors:  []string{},
		}, nil
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.95,\"reason\":\"Matches scope.\",\"recommended_action\":\"read\",\"translated_title_zh\":\"RNA CRISPR 论文\"},{\"id\":\"2\",\"relevance\":\"indirect\",\"confidence\":0.7,\"reason\":\"Partially relevant.\",\"recommended_action\":\"scan\",\"translated_title_zh\":\"基因调控论文\"}]}"}}]}`))
	}))
	defer server.Close()
	settings.ClassifierBaseURL = server.URL

	summary, err := RunSync(settings, RunOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Fetched != 2 || summary.Inserted != 2 || summary.Classified != 2 {
		t.Fatalf("unexpected summary: %#v", summary)
	}

	profileBytes, err := os.ReadFile(settings.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	expectedProfile := `{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[{"id":"rna_bio","label":"RNA Bio"}],"few_shots":[]}`
	if string(profileBytes) != expectedProfile {
		t.Fatalf("profile should remain unchanged, got %s", string(profileBytes))
	}

	sqliteStore, err := store.Open(settings.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteStore.Close()
	first, err := sqliteStore.LatestClassification(1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sqliteStore.LatestClassification(2)
	if err != nil {
		t.Fatal(err)
	}
	if first == nil || second == nil {
		t.Fatalf("missing classifications: %#v %#v", first, second)
	}
	// 模型未返回 topic 时：related 论文落哨兵 none（判定过但无主题）。
	if len(first.TopicTags) != 1 || first.TopicTags[0] != store.TopicNoneID {
		t.Fatalf("unexpected first topic tags: %#v", first.TopicTags)
	}
	if len(second.TopicTags) != 1 || second.TopicTags[0] != store.TopicNoneID {
		t.Fatalf("unexpected second topic tags: %#v", second.TopicTags)
	}
}

func TestRunSyncLeavesProfileUntouchedWhenClassifierReturnsNoTags(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	if err := os.MkdirAll(filepath.Dir(settings.ProfilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	initialProfile := `{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[{"id":"rna_bio","label":"RNA Bio"}],"few_shots":[]}`
	if err := os.WriteFile(settings.ProfilePath, []byte(initialProfile), 0o644); err != nil {
		t.Fatal(err)
	}

	previousFetch := fetchAllFeedsFunc
	defer func() { fetchAllFeedsFunc = previousFetch }()
	fetchAllFeedsFunc = func(_ string, _ feeds.FetchOptions) (feeds.FetchResult, error) {
		return feeds.FetchResult{
			Papers: []store.Paper{{
				SourceURL:      "https://example.com/rss",
				Title:          "RNA paper",
				URL:            "https://example.com/paper-1",
				Journal:        testStringPtr("Nature"),
				Abstract:       testStringPtr("RNA paper."),
				AbstractSource: "rss",
				Raw:            map[string]any{"guid": "abc"},
			}},
			Fetched: 1,
			Errors:  []string{},
		}, nil
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.95,\"reason\":\"Matches scope.\",\"recommended_action\":\"read\",\"translated_title_zh\":\"RNA 论文\"}]}"}}]}`))
	}))
	defer server.Close()
	settings.ClassifierBaseURL = server.URL

	if _, err := RunSync(settings, RunOptions{}, nil); err != nil {
		t.Fatal(err)
	}

	updatedProfile, err := profile.ReadCurrent(settings.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	meta := updatedProfile["meta"].(map[string]any)
	if meta["version"] != float64(1) {
		t.Fatalf("expected profile version to stay 1, got %#v", meta)
	}
}

func TestRunSyncReturnsVerificationRequiredWhenFeedNeedsManualCheck(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	if err := os.MkdirAll(filepath.Dir(settings.ProfilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.ProfilePath, []byte(`{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[],"few_shots":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	previousFetch := fetchAllFeedsFunc
	defer func() { fetchAllFeedsFunc = previousFetch }()
	fetchAllFeedsFunc = func(_ string, _ feeds.FetchOptions) (feeds.FetchResult, error) {
		return feeds.FetchResult{
			VerificationRequests: []feeds.VerificationRequest{{
				URL:    "https://chemrxiv.org/action/showFeed?type=latest&format=rss",
				Target: "cloudflare",
				Reason: "challenge",
			}},
		}, nil
	}

	_, err := RunSync(settings, RunOptions{}, nil)
	var verificationErr *VerificationRequiredError
	if !errors.As(err, &verificationErr) {
		t.Fatalf("expected verification error, got %v", err)
	}
	if len(verificationErr.Requests) != 1 || verificationErr.Requests[0].Target != "cloudflare" {
		t.Fatalf("unexpected verification requests: %#v", verificationErr.Requests)
	}
}

func TestRunSyncTreatsSkippedVerificationWarningsAsNonFatal(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	if err := os.MkdirAll(filepath.Dir(settings.ProfilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.ProfilePath, []byte(`{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[],"few_shots":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	previousFetch := fetchAllFeedsFunc
	defer func() { fetchAllFeedsFunc = previousFetch }()
	fetchAllFeedsFunc = func(_ string, _ feeds.FetchOptions) (feeds.FetchResult, error) {
		return feeds.FetchResult{
			Errors: []string{
				"https://chemrxiv.org/action/showFeed?type=latest&format=rss: manual Cloudflare feed verification is only supported on Windows",
			},
		}, nil
	}

	summary, err := RunSync(settings, RunOptions{
		SkippedFeeds: map[string]string{
			"https://chemrxiv.org/action/showFeed?type=latest&format=rss": "manual Cloudflare feed verification is only supported on Windows",
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Errors) != 1 {
		t.Fatalf("expected one warning in summary, got %#v", summary)
	}
}

func TestFilterNonSkippedErrorsMatchesRedactedPrivateFeed(t *testing.T) {
	const private = "https://news.example/rss/abcdefghijklmnopqrstu"
	errors := []string{feeds.SafeFeedURL(private) + ": skipped", "https://other.example/rss: broken"}
	got := filterNonSkippedErrors(errors, map[string]string{private: "skipped"})
	if len(got) != 1 || got[0] != errors[1] {
		t.Fatalf("non-skipped errors = %#v", got)
	}
}

func TestRunSyncDegradesFailedBatchToSinglePaperClassification(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	settings.ClassifierBatchSize = 5
	writeTestProfile(t, settings)
	stubFetchedPapers(t, 5)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userContent := classifierUserPrompt(t, r)
		if strings.Contains(userContent, `"id":"5"`) {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":["}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.9,\"reason\":\"Relevant.\",\"recommended_action\":\"read\",\"translated_title_zh\":\"单篇论文\"}]}"}}]}`))
	}))
	defer server.Close()
	settings.ClassifierBaseURL = server.URL

	summary, err := RunSync(settings, RunOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Classified != 5 || len(summary.Errors) != 0 {
		t.Fatalf("unexpected summary: %#v", summary)
	}
	assertClassificationCount(t, settings, 5, 5)
}

func TestRunSyncKeepsSuccessfulSinglesWhenOnePaperStillFails(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	settings.ClassifierBatchSize = 5
	writeTestProfile(t, settings)
	stubFetchedPapers(t, 5)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userContent := classifierUserPrompt(t, r)
		if strings.Contains(userContent, `"id":"5"`) || strings.Contains(userContent, `Paper 3`) {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":["}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"1\",\"relevance\":\"direct\",\"confidence\":0.9,\"reason\":\"Relevant.\",\"recommended_action\":\"read\",\"translated_title_zh\":\"单篇论文\"}]}"}}]}`))
	}))
	defer server.Close()
	settings.ClassifierBaseURL = server.URL

	summary, err := RunSync(settings, RunOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Classified != 4 || len(summary.Errors) != 1 || !strings.Contains(summary.Errors[0], "paper 3") {
		t.Fatalf("unexpected summary: %#v", summary)
	}
	assertClassificationCount(t, settings, 5, 4)
}

func TestRunSyncFailsWhenAllClassificationAttemptsFail(t *testing.T) {
	root := t.TempDir()
	settings := testJobSettings(root)
	settings.ClassifierBatchSize = 3
	writeTestProfile(t, settings)
	stubFetchedPapers(t, 3)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":["}}]}`))
	}))
	defer server.Close()
	settings.ClassifierBaseURL = server.URL

	_, err := RunSync(settings, RunOptions{}, nil)
	if err == nil || !strings.Contains(err.Error(), "all classification attempts failed") {
		t.Fatalf("expected all-failed error, got %v", err)
	}
	sqliteStore, openErr := store.Open(settings.DatabasePath)
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer sqliteStore.Close()
	paper, paperErr := sqliteStore.PaperByID(1)
	if paperErr != nil {
		t.Fatal(paperErr)
	}
	if paper == nil {
		t.Fatalf("expected fetched paper to remain persisted")
	}
}

func testStringPtr(value string) *string {
	return &value
}

func TestRepairRejectedDOIDegradesKeyCollisionToWarning(t *testing.T) {
	settings := testJobSettings(t.TempDir())
	sqliteStore, err := store.OpenOrCreate(settings.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteStore.Close()
	now := time.Date(2026, 9, 14, 1, 0, 0, 0, time.UTC)

	// 同一篇论文两行：先入库的一行占了 url: 键，后入库的一行带着 DOI。
	urlKeyedID, _, err := sqliteStore.UpsertPaper(store.Paper{
		SourceURL: "https://example.com/feed",
		Title:     "Shared article",
		URL:       "https://example.com/article",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	doiKeyedID, _, err := sqliteStore.UpsertPaperWithKey(store.Paper{
		SourceURL: "https://example.com/feed",
		Title:     "Shared article",
		URL:       "https://example.com/article",
		DOI:       testStringPtr("10.1000/rejected-doi"),
	}, "doi:10.1000/rejected-doi", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if doiKeyedID == urlKeyedID {
		t.Fatalf("fixture did not create a duplicate row")
	}

	// 清 DOI 需要把键退回 url:，而该键已被重复行占用：这里必须降级成 warning，
	// 让调用方继续分类，而不是中断整批任务。
	warning := repairRejectedDOI(sqliteStore, store.Paper{ID: doiKeyedID, Title: "Shared article", URL: "https://example.com/article"})
	if warning == "" {
		t.Fatalf("expected a warning when the repaired URL key is taken")
	}
	kept, err := sqliteStore.PaperByID(doiKeyedID)
	if err != nil {
		t.Fatal(err)
	}
	if kept == nil || kept.DOI == nil || *kept.DOI != "10.1000/rejected-doi" {
		t.Fatalf("colliding repair must leave the rejected DOI untouched: %#v", kept)
	}

	// 没有重复行时仍然正常清掉 DOI，并且不产生 warning。
	soloID, _, err := sqliteStore.UpsertPaper(store.Paper{
		SourceURL: "https://example.com/feed",
		Title:     "Solo article",
		URL:       "https://example.com/solo",
		DOI:       testStringPtr("10.1000/solo-doi"),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if warning := repairRejectedDOI(sqliteStore, store.Paper{ID: soloID, Title: "Solo article", URL: "https://example.com/solo"}); warning != "" {
		t.Fatalf("unexpected warning for a collision-free repair: %s", warning)
	}
	solo, err := sqliteStore.PaperByID(soloID)
	if err != nil {
		t.Fatal(err)
	}
	if solo == nil || solo.DOI != nil {
		t.Fatalf("expected the rejected DOI to be cleared: %#v", solo)
	}
}

func writeTestProfile(t *testing.T, settings config.Settings) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(settings.ProfilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.ProfilePath, []byte(`{"meta":{"name":"Test","version":1,"created_at":"2026-05-16T00:00:00Z","updated_at":"2026-05-16T00:00:00Z","source_description":"test"},"scope":"RNA biology","relevance_rules":{"direct":["RNA"],"indirect":[],"unrelated":[]},"topic_taxonomy":[],"few_shots":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func stubFetchedPapers(t *testing.T, count int) {
	t.Helper()
	previousFetch := fetchAllFeedsFunc
	t.Cleanup(func() { fetchAllFeedsFunc = previousFetch })
	fetchAllFeedsFunc = func(_ string, _ feeds.FetchOptions) (feeds.FetchResult, error) {
		papers := make([]store.Paper, 0, count)
		for i := 1; i <= count; i++ {
			papers = append(papers, store.Paper{
				SourceURL:      "https://example.com/rss",
				Title:          fmt.Sprintf("Paper %d", i),
				URL:            fmt.Sprintf("https://example.com/paper-%d", i),
				DOI:            testStringPtr(fmt.Sprintf("10.1000/test-paper-%d", i)),
				Journal:        testStringPtr("Nature"),
				Authors:        []string{"Test Author"},
				Abstract:       testStringPtr("RNA paper."),
				AbstractSource: "rss",
				Raw:            map[string]any{"guid": fmt.Sprintf("paper-%d", i)},
			})
		}
		return feeds.FetchResult{Papers: papers, Fetched: count, Errors: []string{}}, nil
	}
}

func classifierUserPrompt(t *testing.T, r *http.Request) string {
	t.Helper()
	defer r.Body.Close()
	var payload map[string]any
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	messages := payload["messages"].([]any)
	return messages[1].(map[string]any)["content"].(string)
}

func assertClassificationCount(t *testing.T, settings config.Settings, total int, expected int) {
	t.Helper()
	sqliteStore, err := store.Open(settings.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteStore.Close()
	found := 0
	for id := int64(1); id <= int64(total); id++ {
		classification, err := sqliteStore.LatestClassification(id)
		if err != nil {
			t.Fatal(err)
		}
		if classification != nil {
			found++
		}
	}
	if found != expected {
		t.Fatalf("expected %d classifications, found %d", expected, found)
	}
}

func assertClassificationRowsByPaper(t *testing.T, settings config.Settings, expected map[int64]int) {
	t.Helper()
	db, err := sql.Open("sqlite", settings.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for paperID, want := range expected {
		var got int
		if err := db.QueryRow(`SELECT COUNT(*) FROM classifications WHERE paper_id = ?`, paperID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("paper %d classification rows = %d, want %d", paperID, got, want)
		}
	}
}
