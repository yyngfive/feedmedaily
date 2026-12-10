# FeedMeDaily Architecture

## Overview

FeedMeDaily is a local-first literature triage app for journal RSS feeds. The current product is built around a Go backend service, a Windows tray runtime, a React review UI, a local SQLite database, and profile-driven LLM classification.

## Repository Structure

- `cmd/feedmedailyd/`: production Go backend entrypoint
- `cmd/feedmedaily-tray/`: Windows tray runtime entrypoint
- `cmd/feedmedaily-protected-verifier/`: Go native WebView2 helper for host-scoped protected-feed verification
- `internal/api/`: HTTP API handlers, job endpoints, verification endpoints, and static asset serving
- `internal/classifier/`: Go classifier client, provider adapter, prompt shaping, and bounded retry handling
- `internal/config/`: settings schema, shared fixed model catalog, local config editing, and path resolution
- `internal/feeds/`: feed fetch client, generic RSS/Atom/RDF parser, and publisher-specific extractors
- `internal/jobs/`: sync pipeline, reclassify and database-cleanup flows, and background job orchestration
- `internal/llmusage/`: thread-safe per-job LLM usage collection and immutable DeepSeek pricing snapshots
- `internal/metadata/`: conditional metadata enrichment via DOI/OpenAlex/Crossref lookups
- `internal/profile/`: profile validation, generation, and persistence helpers
- `internal/runtime/`: shared runtime paths, version, mode, process, and app metadata helpers
- `internal/store/sqlite/`: SQLite persistence for papers, classifications, feedback, proposals, Zotero status, cleanup-review audit records, and per-job LLM usage
- `internal/trayapp/`: tray lifecycle, scheduling, backend supervision, and autostart
- `internal/zotero/`: Zotero Web API integration
- `web/`: Vite + React + TypeScript frontend organized into app orchestration, feature modules, API/data adapters, and shared UI/types

## Production Flow

1. Feed subscriptions are stored in `data/rss_feeds.json`.
2. `feedmedailyd` fetches feed content through a layered Go pipeline: HTTP client, generic RSS/Atom/RDF parser, and publisher-specific extractors. After the first pass, feeds that failed on transient transport errors (DNS lookup failures, timeouts, dropped connections) are re-fetched in up to two end-of-run retry passes about 10s and 30s later, so a brief resolver outage no longer drops those journals for the day; HTTP status failures, challenge verification, and parse errors are not retried.
   Kill-the-news RSS feeds use their `generator` marker to route RSC issue-alert emails through a dedicated extractor. One email becomes DOI-keyed papers with the journal taken from that email's subject and checked against its HTML; account and confirmation emails produce no papers. The Feeds UI temporarily omits new email subscriptions while keeping existing ones visible and removable: subscription rows carry an `email_source` reference and never store the private URL, which resolves per run from the `SCIRSS_EMAIL_FEED_URL` secret setting; targeted sync, warnings, and dedup use the stable `email:<source>` identity, and verification payloads redact the URL with SafeFeedURL. At report time, article-level journal metadata takes precedence over the aggregate feed title.
3. Papers are deduplicated and upserted into `data/literature.sqlite`.
4. Metadata enrichment runs only when core fields such as DOI, authors, journal, or usable abstract content are missing. Externally resolved records are validated against both the paper title and the publication date, and a DOI whose record fails either check is dropped so linking falls back to the publisher URL; the title comparison ignores whitespace so RSS subscript rendering (`CO 2` against `CO2`) is not read as a mismatch, and a dropped DOI whose publisher-URL key is already held by a duplicate row is reported as a job warning instead of failing the whole batch. Enrichment writes back under the row's stored `paper_key` so a newly found DOI never splits a paper into duplicate rows.
5. The classifier evaluates papers against the active `data/classification_profile.json`.
6. Classifications, feedback, profile proposals, Zotero save status, and completed-job LLM usage are persisted in SQLite.
7. A manually launched database-cleanup job scans all papers without classifications, removes only exact URL/DOI duplicate copies whose titles agree, repairs explicit DOI metadata mismatches while retaining the article, and sends title-only, DOI-conflict, or uncertain cases to a persistent review queue before classification.
8. `feedmedailyd` serves `web/dist` and exposes the local JSON API surface.
9. The API service keeps a long-lived SQLite handle open for request reuse. The UI requests `/api/report/latest?view=home` for the initial reading results, then loads the full SQLite-backed report in the background.

`papers.id` is an internal SQLite record identifier, not a user-readable paper identity. Any paper-specific UI/job notice or structured diagnostic log (including sync warnings, classification errors, feedback/reconciliation items, cleanup reviews, and confirmations) must provide the RSS title and article URL together; the numeric ID may be supplemental. If DOI repair tries to re-key a paper to a URL key that another row already owns, it reports the collision and leaves both rows intact. The normal classification flow treats each remaining unclassified row independently; later cleanup applies its existing conservative duplicate rules, and already-classified duplicate rows are kept.

## Runtime Surfaces

### Go backend service

`cmd/feedmedailyd/` is the supported local backend for source mode and packaged builds. It owns:

- app/runtime endpoints such as `/api/app/health`, `/api/app/meta`, `/api/app/update`, `/api/app/open`, and `/api/app/exit`
- settings endpoints for config, feeds, and scheduler
- report, feedback, paper-read, and profile proposal APIs
- profile bootstrap, proposal generation, proposal apply/reject, and reclassify flows
- Zotero recursive collection-tree listing and save flows
- admin job endpoints including sync, reclassify, database cleanup, and cleanup-review decisions
- protected-feed verification start, callback, and completion endpoints
- structured job-progress payloads for fetch, metadata, classification, report refresh, and profile-generation status updates
- static React asset serving and SPA fallback

`Run Sync Now` is fully owned by Go end-to-end: feed fetch, ingest, conditional metadata enrichment, classification, report refresh, and background job state all run through `feedmedailyd`. The same `/api/admin/run` endpoint also accepts an optional saved-feed URL list so Dashboard can run a targeted manual sync without changing the stored subscriptions. Sync launch is single-flight across full and targeted runs: while a sync is queued, running, or waiting for verification, another launch request returns the existing job instead of starting a second pipeline. The Dashboard disables its Sync button while that active job is visible and exposes `Stop sync`; `POST /api/admin/jobs/{id}/cancel` propagates cancellation through the current feed/LLM context and verification wait, then records a terminal `cancelled` job without rolling back already persisted papers or completed classification batches. A later sync asks SQLite for papers without a classification, so it skips completed batches and resumes work from the remaining papers. The backend registry remains the concurrency authority for UI, tray, and concurrent API callers.

Database cleanup is a separate cancellable pipeline job exposed through `/api/admin/cleanup`. It snapshots the SQLite file with `VACUUM INTO` before mutation, builds exact duplicate components from normalized URL/DOI keys, retains a classified or oldest canonical row, moves feedback/Zotero references, and deletes only unclassified duplicate rows when the normalized titles agree; the retained row takes over the deleted copy's DOI — and adopts the DOI-based `paper_key` when that key is free — only when the deleted copy's DOI arrived with its feed item, which its stored `doi:` key proves, so the next fetch resolves to the surviving row instead of recreating the duplicate. A DOI that enrichment guessed later (`url:`/`title:` key) is left behind, because the feed entry for that article carries no DOI and the next fetch reaches the retained row by its URL key anyway. Duplicate pairs where both rows are already classified are left untouched by design. Duplicate entries that both have DOI values but still have non-matching normalized titles become a DOI-conflict review instead of an automatic deletion; title variants such as `Inside Back Cover:` remain ordinary duplicate reviews. A standalone DOI is cleared and re-keyed to its publisher URL only when Crossref or OpenAlex provides an explicit title/date mismatch; provider failures and incomplete records are persisted in `cleanup_reviews` and are never auto-deleted. Review decisions (`keep`, `delete`, `delete_match`, `clear_doi`, or `clear_match_doi`) are audit-stamped and applied through the same serialized pipeline; title-duplicate reviews let the user choose either side to delete, while DOI-conflict reviews only let the user clear one side's DOI or keep both entries unchanged. The retained unclassified article remains queued for the next cleanup batch. Title-duplicate reviews are keyed per unordered paper pair, so one keep or delete decision covers both scan directions instead of creating a mirrored review for the other paper. Deleting a paper closes every pending review that references it as candidate or matched, and startup repairs legacy pending reviews whose matched paper no longer exists; both prevent a review with no actionable decision from pausing bulk classification forever. Bulk classification pauses whenever any pending review remains and resumes only on a later cleanup run after review completion. Pre-cleanup `VACUUM INTO` snapshots are pruned to the newest ten after each successful backup. Legacy deferred rows migrate to pending.

The job polling endpoints expose both human-readable messages and structured progress fields so the UI can show stage-aware status such as current feed `i/N`, metadata/classification completion percentages, step-based profile generation progress, and structured latest-job summaries. Sync warning details are read from the existing job result errors and matched back to the current feed list by URL.

Every LLM-backed job owns one explicit thread-safe usage collector and uses the built-in provider pricing catalog for the job. Classifier batches, retries, single-paper degradation, title translation, profile generation, validation, JSON repair, and thinking fallbacks record each successful provider response exactly once, including its response timestamp. When the job reaches `completed`, `failed`, or `cancelled`, its token totals and pricing snapshot are copied into `JobInfo.llm_usage` and persisted as one `llm_usage_jobs` row. Ledger persistence failures are warnings and never change the business job outcome. Official DeepSeek requests use Beijing-time weekday peak/off-peak rates; `deepseek-v4-pro` keeps its Pro rates because DeepSeek withdrew the planned 2026-09-14 Flash-routing change in a revised announcement, and official GLM-5.3-Flash requests use cached-input, ordinary-input, and output rates, with OpenAI-style cached-token details normalized by the adapter. For any supported official provider, input tokens left unclassified because the response omitted cache details are conservatively treated as cache misses; inconsistent or unknown usage remains `unavailable`. Token pricing is not exposed through Settings or environment variables. Existing-database migrations and narrowly scoped historical pricing repairs run when the backend starts, before Dashboard opens its read-only store; incomplete-cache rows are repaired only when one saved model/rate snapshot makes recalculation unambiguous. Dashboard reads the last three days through `/api/admin/llm-usage`, while SQLite retains the full history.

The API service reuses long-lived read and write SQLite stores with WAL and a busy timeout. `/api/report/latest` streams papers in first-seen order and selects the latest classification through the existing paper/time index within the same SQL statement. Legacy databases opened without that index use a window query for classifications. Feedback and Zotero status are still joined in the report query. Startup migration indexes the last-checked timestamp where the schema has that column, so the report's update timestamp can be read from the index. `/api/app/update` keeps a short-lived in-memory status cache for routine background hydration, while page initialization and manual checks use its force-refresh path when they need a current result.

### Protected-feed verification

Cloudflare-protected or challenge-gated feeds use a Windows-first verification assist flow:

- a fetch job can move to `waiting_for_user` when the backend detects a challenge page or a Cloudflare-style `403`
- the backend starts a dedicated native WebView2 verifier helper with a persistent host-scoped profile under `data/verification-profiles/<host>`; its normal, sized host window initially stays hidden while the browser continues navigating and capturing XML
- protected-feed requests are grouped by `verification_host`, so one verifier session can walk multiple feeds on the same host without reopening a fresh challenge flow for each feed
- once the protected page resolves to RSS/Atom/RDF content, the verifier POSTs the captured XML back to `/api/feeds/verification/callback`
- when a navigation completes without a readable response body for the feed URL, the helper reads the XML from the page it displays shortly after: plain-text documents (Chromium shows `application/rss+xml` and other feed types as text) or the XML viewer's source tree (`application/xml`, `text/xml`). The read is logged as `document xml` and returned through the same callback as a response body
- if a challenge persists for 8 seconds, or a feed has not produced XML after 30 seconds, the helper restores and foregrounds its window before posting `needs_user`; both timers are scoped to the current feed and cancelled when moving on, so later feeds retain the same fallback
- the helper follows the Windows system proxy by default. A navigation that fails with a connection-level `WebErrorStatus` (unreachable, timeout, connection aborted/reset/disconnected, cannot connect, host name not resolved, proxy authentication required) before the host answered it is logged with that status and reported through a `network_error` callback right away. WebView2 also reports `connection aborted` after the host answered, for a response Chromium will not display such as `application/rdf+xml`; that stays on the current path like certificate, redirect, and HTTP errors, and a canceled navigation is not counted as a failed attempt
- a navigation failure reported after a challenge response belongs to the challenge flow: the page replaces its own navigation when it reloads after approval, and WebView2 reports the replaced navigation as failed. The helper logs it as `navigation replaced by challenge reload` and neither retries nor switches paths, because the retry would cancel the reload in flight and be reported as a connection failure
- on `network_error` the backend terminates the helper and relaunches it with `--proxy-mode direct`, alternating between the system proxy and a direct connection at most twice per request. Direct mode uses a separate `data/verification-profiles/<host>-direct` profile, because WebView2 processes that share a user data folder share one browser process. Once the hand-offs are used up, the last window keeps retrying and the job carries the connection reason in `verification_connection_error`, so the Dashboard reports an unreachable host instead of a pending Cloudflare check
- a helper terminated for the hand-off can exit while its successor is still inside the 900 ms startup grace period, and a proxy can fail that fast. The backend attributes each process exit to the process object that started it, so the replaced helper neither fails the verification as a start failure nor marks its running successor as exited, and a job message is only replaced by a newer connection report
- the helper must be built with the `native_webview2loader` tag (both source-mode builds and `tools/build_go_tray.ps1`): go-webview2's pure-Go loader drops `AdditionalBrowserArgs`, and a direct-mode helper refuses to start on a build without that tag
- an explicit Reopen Verification Window request passes `--show-window`, bypassing quiet recovery and displaying the same host profile immediately; background recovery does not use process-launch flags that could prevent later window display
- the backend judges a verifier window that exits early by its delivery state, not by how fast it returned: a warm `verification-profiles` host profile finishes the capture in ~500 ms without human input, and that fast exit is a success as long as the callback delivered XML; captured XML is kept even when the verification path also reports a warning, so a protected feed cannot silently lose its window of papers
- the backend resumes the paused fetch loop by injecting that XML into the normal Go feed parser without restarting already completed feeds
- if the verifier exits without captured XML, the job stays in `waiting_for_user` and the admin panel can switch that same verification into a system-browser fallback via `/api/feeds/verification/browser`
- browser fallback does not try to reuse browser cookies automatically; instead the user completes the challenge in their normal browser, copies the final raw RSS/Atom/RDF source, and submits it to `/api/feeds/verification/manual-submit`
- successful manual submissions are validated through the same feed parser path as normal fetches before the paused sync resumes

The backend also persists host-level verification session metadata in `data/verification-sessions.json`, including verifier kind, current session state, and the latest success/failure timestamps. That lets later sync runs try verified hosts optimistically first, then fall back to `needs_reverify` when a site challenges again.

The Go native helper in `cmd/feedmedaily-protected-verifier/` now serves as the default path for all protected hosts, not just ACS. The product treats verification as a host-scoped session rather than a single-feed callback, so the same verified WebView2 session can capture multiple same-host RSS responses and return those XML bodies to the active fetch loop. Feed fetching is internally sorted by host for execution only, preserving the user's saved feed list while allowing one host verification to cover the remaining same-host feeds; successful feeds are kept in memory for that sync and are not refetched after verification resumes. Helper diagnostics are written under `logs/protected-verifier/`, and the backend terminates a verifier process if its pending verification request times out so stale helper windows do not accumulate. Release builds package this helper as `{app}\FeedMeDailyProtectedVerifier\FeedMeDailyProtectedVerifier.exe`; source mode builds the same Go helper into `.tmp/runtime-bin/FeedMeDailyProtectedVerifier/FeedMeDailyProtectedVerifier.exe`.

Current limitation: even with a persistent verifier profile, some publisher challenges may still trust the user's full system browser more than an embedded WebView2 surface. The manual browser/XML fallback therefore remains part of the supported recovery path for protected feeds.

### Windows tray runtime

`cmd/feedmedaily-tray/` is the Windows app shell. It is responsible for:

- single-instance tray lifecycle
- ensuring the local backend is available while the tray is active
- opening the browser UI
- triggering `Run Sync Now`
- launch-at-login
- tray-owned local daily scheduling

Packaged builds ship the tray executable as the primary desktop entrypoint. Installer completion launches it with `--open` by default, starting the tray and Web UI together. Desktop/Start Menu shortcuts use `--open-if-running`: a first invocation starts the tray, while a later invocation posts an open message to the config-scoped existing tray. Login autostart launches the tray without either flag. In source mode, the tray builds or launches the local Go backend as needed.

Before an installer update replaces packaged files, Inno Setup extracts the new tray binary as a temporary shutdown helper. The helper checks whether the installed instance is running, asks for confirmation in interactive installs, then stops the backend through `/api/app/exit`, waits for it to exit, and closes the hidden tray window; Restart Manager remains enabled as a final file-in-use fallback.

New scheduler settings default to enabled at local time `09:00`. Existing saved scheduler settings remain authoritative. The Web scheduler form uses the same time fallback so the tray, API, and UI do not present different first-run times. Automatic runs require the Windows tray to be running.

## Data Model And State

### User-local state

These files are local machine state and must not be committed:

- `.env`
- `data/classification_profile.json`
- `data/literature.sqlite`
- `data/rss_feeds.json`

### LLM roles

There are two configurable model roles backed by one shared catalog: classification and profile generation/revision can each select `deepseek-flash`, `deepseek-v4-pro`, `glm-5.3-flash`, `glm-5.3`, `qwen3.8-flash`, `qwen3.8-max-0902`, `mimo-v2.6-flash`, or `mimo-v2.6-pro`. Each role keeps its own default (`deepseek-flash` for classification and `deepseek-v4-pro` for Profile), while credentials are shared by provider.

The shared catalog owns provider endpoints and supported thinking contracts for both roles. DeepSeek retired the `deepseek-v4-flash` call name and serves DeepSeek-V4.1-Flash behind `deepseek-flash`; retired DeepSeek Flash names stay readable in saved selections, `.env` files, and structured updates, and resolve to that same catalog entry instead of being dropped or migrated to another provider. Legacy MiMo V2.5 classifier and profile IDs resolve to the current V2.6 Flash and Pro entries. The global `SCIRSS_CLASSIFIER_THINKING` preference is exposed under Model → Advanced and can only toggle the lowest supported level: DeepSeek Flash and Pro, Qwen Flash and Max, and MiMo Flash and Pro use their provider's lowest supported control; GLM-5.3 variants always remain `enabled` with `reasoning_effort=low` and deterministic sampling even when the preference is disabled. Disabled DeepSeek sends `thinking.type=disabled`; disabled Qwen sends `reasoning_effort=none`; disabled MiMo sends `thinking.type=disabled` with its documented `max_completion_tokens` field. DeepSeek and MiMo requests use a 4096 completion-token floor while thinking is enabled, without lowering a larger batch-derived limit. The shared adapter is used by batch classification, single-paper degradation, title translation, and connection tests; title translation remains forced to non-thinking mode. Managed providers never enter the generic disabled-thinking fallback, and no request automatically switches providers.


The classifier entries use their catalog-owned base URLs and their own keys:

- classifier keys: `SCIRSS_DEEPSEEK_API_KEY`, `SCIRSS_GLM_API_KEY`, `QWEN_API_KEY`, and `MIMO_API_KEY`
- profile models reuse the same per-provider classifier keys; the legacy DeepSeek-only `SCIRSS_PROFILE_API_KEY` / `SCIRSS_PROFILE_BASE_URL` / `SCIRSS_PROFILE_MODEL` remain honored as a migration fallback, and an unknown custom legacy provider keeps running unmanaged

`SCIRSS_PROFILE_DEFAULT_MODEL` selects from the same eight entries; each entry's `configured` state comes from the shared provider key, and the selected entry feeds the flat profile settings consumed by `internal/profile`. The profile request builder applies per-provider thinking controls: DeepSeek pins `reasoning_effort=low` with a 16384 output floor (even low effort measured over 8192 reasoning tokens on the proposal task), Qwen maps the preference to `reasoning_effort` (`low`/`none`) with an 8192 floor, MiMo — which exposes no effort level — uses `thinking.type` plus `max_completion_tokens` with a 16384 floor because its default-depth reasoning alone exceeds 8192, and Zhipu GLM-5.3 — an always-thinking model — pins `reasoning_effort=low` with an 8192 floor but never receives a disabled toggle. Thinking-enabled profile calls use a 300-second HTTP timeout because several providers stream for minutes; thinking-disabled calls keep the historic 60-second budget. Provider responses log `finish_reason` and reasoning-token counts so thinking-budget truncation is diagnosable, and topic labels that models illegally attach to unrelated or scope changes are stripped instead of failing the proposal. The `POST /api/settings/profile-models/test` job remains available for Profile-specific connection checks. Onboarding and Settings → Model use one shared model-settings editor: the classifier and Profile defaults appear as two stacked selectors above one masked API key and connection-test row per provider. Both roles can select every configured model supported by that provider.

`SCIRSS_CLASSIFIER_ENABLED_MODELS` and `SCIRSS_CLASSIFIER_DEFAULT_MODEL` select enabled catalog entries. Legacy `SCIRSS_CLASSIFIER_API_KEY/BASE_URL/MODEL` values remain readable for migration and are materialized into the matching provider key on the first structured save; `SCIRSS_CLASSIFIER_THINKING` is the current global managed-classifier preference, and environment overrides stay authoritative.

The code owns the prompt shell and response schema. User interest boundaries, topic taxonomy, notes, and few-shot guidance live in the profile file. The classifier prompt applies profile rules in priority order: unrelated exclusions are checked first as a veto, then direct rules, then indirect rules. The compact model response contains relevance, confidence, a concise reason, and translated title; it no longer requests `decision_trace` or `recommended_action`.

The current classification path stores relevance, confidence, reason, recommended action, and translated title. Recommended action remains part of the local API/database compatibility shape but is derived deterministically by the application (`direct -> read`, `indirect -> scan`, `unrelated -> skip`) rather than generated by the model. Classifier requests use bounded retry handling for transient provider failures and malformed JSON responses; if a batch still fails, sync and reclassify jobs fall back to single-paper classification so successful papers can still be persisted.

### Topics

The profile carries a live topic registry (`topic_taxonomy`, `{id, label}` entries with system-assigned immutable ids) and each direct/indirect rule carries at most one topic id tag (legacy multi-tag entries deterministically truncate to the first); unrelated rules and scope never carry topics. The classifier assigns each related paper at most one topic in the same call: it picks the best-fitting id among the topics of matched rules, and returns no topic when no tagged rule fits. Stored classifications keep the assignment in the existing `topic_tags_json` column with three states: an empty array means "no topic decision recorded" (legacy rows and unrelated papers), the reserved sentinel `none` means "processed but nothing fits" (also written when the model returns an unknown id, as an anti-hallucination guard), and a real id is the assigned topic. Labels resolve for display through the current registry, so renaming a topic is a pure display change; deleting a topic leaves orphan ids that render as unassigned until a reclassification.

Profile editing matches topic drafts by stable local keys, including entries without persisted ids. Deletion removes only that topic's rule references. Proposal rewrites/merges preserve source tags when `topics_after` is omitted or null; an explicit empty array clears them. Merging differently tagged rules without an explicit topic decision is rejected. Deleted feedback topics reopen and submit as `No topic`.

Existing related papers are backfilled through the admin reclassify scope `topics`, a topic-only pass that keeps the stored relevance decision and appends a new classification row with only the topic result; it reuses the cancellable background job machinery and is always manually triggered.

Topic feedback is part of `Mark wrong`: the feedback modal offers the registry topics plus "no topic" and can create a new registry entry inline through `POST /api/profile/topics` (label-idempotent, bumps the profile version). Feedback rows store `original_topic`/`corrected_topic` next to the relevance columns, and the profile model may respond to topic feedback with rule tag changes (`topics_before/topics_after` on rule changes) and add-only topic changes in a proposal; it never merges, splits, or deletes topics. Applying a proposal resolves topic labels to registry ids (creating ids for accepted topic additions) and fails when an accepted rule change references a label no accepted topic change provides.

`/api/report/latest` carries a `topics` block with the registry snapshot, per-topic counts, an `unassigned` count (sentinel plus orphan ids), and an `unprocessed` count (related papers never put through a topic decision), so the review workspace can filter and render topics without a separate profile request.

Classifier defaults are DeepSeek V4.1 Flash (`deepseek-flash`) with thinking disabled and batch size `5`. Advanced settings can enable only the lowest provider reasoning level; GLM cannot be disabled. Managed providers and the legacy generic path retain bounded same-model retries. Each sync/reclassify/model-test job captures its resolved model, key, effective provider controls, batch settings, and thinking token floor at queue time, so changing the default or thinking preference affects only later jobs; the provider pricing remains built in and fixed.

### Configuration handling

Editable local configuration is exposed through the UI:

- secret values are written only to local config storage
- secrets are never echoed back to the frontend in plain text
- each field reports whether its value comes from local config, the system environment, or a built-in default
- first-run onboarding and Settings → Model share one model-settings editor with stacked classifier and Profile default selectors, plus one masked API key and connection-test row per provider; onboarding Advanced Settings does not expose the legacy Profile base URL or model-name inputs
- onboarding and Settings use the same model catalog for both roles; each role keeps its own default, while one provider key enables that provider's supported models for both roles
- connection tests run as `model-test` jobs, record token usage without saving unsaved keys, and warn that a small amount of provider quota is consumed
- saving local configuration reloads the running backend settings immediately, so follow-up jobs in the same session use the new API keys and model settings
- the active profile file path is fixed at `data/classification_profile.json` under the current runtime data directory and is not user-configurable

## UI Architecture

Frontend source ownership is feature-oriented:

- `web/src/app/`: application composition, loading gates, shared messages, and data-refresh orchestration
- `web/src/features/`: admin, onboarding, profile, and paper-review behavior and UI
- `web/src/api/` and `web/src/data/`: local HTTP client and generated feed catalog
- `web/src/shared/`: shared UI components and cross-feature types

The main app uses a three-column layout:

- left: filters and navigation context
- center: virtualized paper list
- right: paper detail panel and actions

Behavioral baseline:

- if no profile exists, onboarding is shown first with split basic/advanced settings, standalone settings saving, bootstrap job status, and an editable initial profile review card
- if a profile exists, the three-column review shell renders immediately. The first response supplies up to 40 cards per relevance and exact relevance counts for the unread 30-day window. The UI can show the first 40 cards of a relevance tab or its empty state while the full report loads. Filters needing the full library wait for it, as do paper edits and bulk read actions.
- if a profile exists but no feeds exist, the app switches into a feed-initialization empty state once feed loading resolves
- the default review view is `Unread + Last 30 days`
- FiltersSidebar owns filters and report/profile context; relevance counts appear only in PaperListSection. The workspace has no footer; Settings → App owns app exit, version/update information, and directory-opening actions.
- paper cards prioritize titles and metadata, with classification/feedback chips below; DetailPanel owns a two-column action group (`Open article`, read state, Zotero, feedback) and a single scrolling reading surface for authors and abstracts. Shared CSS maps HeroUI surfaces and controls to 8px container/control radii and three palettes: Black (default monochrome), Green (classic), and Blue (HeroUI default, blue/violet/gray relevance). Settings → App changes `useAppState`'s color theme, applied through `data-palette` and saved as `feedmedaily-color-theme` in browser storage independently of light/dark mode. Monochrome relevance chips use solid/soft/outlined treatments; other palettes use colored soft chips. Success/warning/error remain semantic status colors. The original folded-paper/RSS logo is recolored black and exported once for the Web header, favicon, README, tray, installer, shortcuts, and uninstall entry.
- Zotero collection loading (including Settings connection testing) fetches the library-wide collections endpoint in pages of 100 and reconstructs parent paths locally from `parentCollection`, without per-folder network requests. Collection data remains freshly fetched on each load.
- paper cards stay summary-only
- paper actions live in the detail panel
- the settings drawer uses stable sidebar navigation for `Dashboard`, `Feeds`, `Profile`, `Model`, and `App`, with a horizontal fallback on narrow screens: Dashboard prioritizes active jobs and progressively discloses targeted sync, reclassification, and usage; Feeds edits an isolated local draft and opens catalog/custom additions as a focused secondary view; Profile keeps one primary review document and a secondary feedback queue; Model keeps credentials and defaults visible while tuning stays under Advanced with one save action; token pricing is built in and not editable; App owns visible update/runtime information followed by separate Zotero, scheduled-sync, and local-app panels. All single expandable settings use the same soft-surface HeroUI Disclosure pattern instead of native `details` elements.
- `Settings -> App -> About and updates` exposes the manual force-refresh action. Every Web UI mount, including a browser refresh, also starts a force-refresh check in the background; when a newer version is found, the shared TopBar message banner announces it and directs the user to `Settings -> App`.
- app-update, scheduler, settings, proposal, and feedback hydration are non-critical background loads and must not block the card list from appearing
- `Mark as read` and feedback mutations commit their local UI result first and use a non-blocking report reconcile pass afterward, so the card list stays visible during background refreshes

### Packaged update distribution

- packaged builds still direct installer downloads and release notes to GitHub Releases
- update checks read the fixed DNS TXT record `feedmedaily-update.stassenger.top`
- the TXT record must contain `version=<semver>;url=<release-url>`, with a 600-second TTL on the current Aliyun DNS plan
- release builds still generate `dist/update.json`, and GitHub Releases must upload it as an asset for older installed clients that read `latest/download/update.json`
- update checks are not user-configurable through `.env` or the settings UI; release publishing updates GitHub Releases first, then runs `tools/update_release_dns.ps1` to update the DNS TXT record through Aliyun OpenAPI

## Profile Lifecycle

1. The user describes research interests during onboarding.
2. The profile model generates an initial profile proposal.
3. The user reviews and can edit the pending onboarding proposal before accepting it.
4. Accepting onboarding first applies the pending proposal and then saves the edited draft as the current profile.
5. Future classifications use that profile.
6. User feedback can generate new full-profile proposals.
7. Applying a proposal reclassifies only papers linked to that proposal feedback. This reclassification runs as a cancellable background job instead of blocking the apply request; with no linked papers the apply response only rebuilds the report synchronously.
8. Manually saving the profile reclassifies papers whose feedback is still open (corrections not yet fulfilled), so pending corrections take effect under the updated rules; closed feedback is never re-run by this scope.
9. When a reclassification job finishes it reconciles recorded feedback corrections against the papers' latest classification: proposal-apply jobs check the feedback linked to the applied changes, manual runs check still-open feedback on the reclassified papers. The job result reports how many corrections were fulfilled and lists unfulfilled ones (paper, corrected value, current value). Applying a proposal records prompt usage without closing feedback. Reconciliation closes only fulfilled corrections; unfulfilled feedback remains open (including explicitly linked legacy closed records) so the next proposal can see it. Cancellation or failure before reconciliation leaves feedback open, and pending-correction chips on paper cards hide once the latest classification satisfies the correction.

Supported admin reclassification scopes:

- `today`, using the server's local calendar day and paper `first_seen_at`
- `feedback`
- `all`
- `count`, selecting the requested number of newest papers from `0` through the current database paper count
- `unclassified`, selecting papers without any classification record so cancelled or failed batches can be backfilled without re-sending classified papers
- `topics`, selecting related papers without a real topic (never processed, sentinel, or orphaned id) for the topic-only backfill pass described above
- `custom`, intersecting selected canonical journal identities with optional inclusive local-calendar `first_seen_at` bounds

Dashboard presents reclassification scopes in a single selector; `Custom range` adds journal search/multiselect, optional inclusive local first-seen dates, and a live classified/unclassified count preview. A stable fingerprint of matching paper IDs is rechecked at launch, before scheduling classifier calls. Release catalog generation records each verified `sci-rss-list` URL, canonical journal name, and feed scope. Current SRL entries provide `feed_scope` and `canonical_journal`, which the generator treats as authoritative; limited label-and-note inference remains only for legacy entries that lack those fields, with no publisher URL allowlist. The generated catalog also retains `feed_type` and `feed_name` as feed-variant metadata. At report time, a `single_journal` feed's exact URL mapping wins over article-level citation text, while a `multi_journal` feed prefers the article's journal; subject and platform collections retain their mapped identities. Exact source aliases resolve before generic volume/issue cleanup, which is used only when no applicable URL mapping exists and the cleaned base name is in the source catalog. The Go binary embeds this source-derived catalog, so report reads do not make network requests. `/api/report/latest` retains `journal` and `feed_title` while adding `journal_key` and `journal_display`; subject collections keep their platform and discipline distinct, and unknown names remain distinct. Sync, reclassification, cleanup, and work-data backup are mutually exclusive under the process pipeline lock; proposal-triggered reclassification waits until it frees. Backups are non-cancellable pipeline jobs and do not create LLM-usage records. A manual backup stores a SQLite `VACUUM INTO` snapshot, current profile and subscriptions (listing absent files), checksums, and restore instructions under `DataDir/backups`; credentials, application settings, logs and report caches are excluded. The archive is validated before atomic publication and is not automatically pruned. Snapshot work uses a configuration mutex shared by profile and subscription writers. In Settings → App → Local app, `Save app settings` applies the host/port fields; creating and downloading work-data backups are separate actions.

## Reporting

The supported report read path is the live `/api/report/latest` API backed by SQLite and current profile state.

The initial `view=home` query ranks eligible paper IDs by the latest classification and review date before loading card and detail data. This keeps the initial payload bounded while reusing existing paper, feedback and Zotero decoding. The full report is still used for subsequent refreshes and complete-library interactions.

That report path is optimized for the current UI by using batched SQLite reads and lightweight `raw_json` extraction for card-list fields such as abstract HTML and abstract images.

Legacy disk report artifacts under `reports/` remain compatibility or export leftovers. They are no longer the primary source of truth for the app UI or runtime verification.

## Maintenance Rule

When runtime boundaries, ownership between modules, or primary user workflows change, update this file in the same change.
