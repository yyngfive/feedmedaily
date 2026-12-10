# Changelog

This changelog is grouped by version number and records each version relative to the previous released version.

The latest released version is `0.8.1`. The next planned release is `0.8.2`, so unreleased product changes should be added under `0.8.2` until that version ships.

## 0.8.2 (Unreleased)

Changes since `0.8.1`:

### Fixed

- A paper no longer appears twice in the library when its DOI only becomes available one sync after the article itself. Sync now reuses the existing row that matches the article URL instead of adding a second entry, so the existing classification stays on the row that is shown.
- DOI verification now compares against a publisher's online-first date and tolerates the month-level gap before an article is assigned to a print issue. Valid DOIs from online-first journals such as Nucleic Acids Research and Science are no longer discarded, and the DOI is no longer dropped from papers whose only mismatch was that issue-date lag.

## 0.8.1 (2026-12-10)

Changes since `0.8.0`:

### Changed

- The reading workspace shows its first papers or the matching empty state while the rest of the library loads in the background.

## 0.8.0 (2026-12-07)

Changes since `0.7.2`:

### Changed

- Web UI now uses a black, white, and gray theme in light and dark modes. Direct, Indirect, and Unrelated use solid, soft, and outlined labels; status messages retain semantic colors.
- Settings → App now offers Black (default), Green, and Blue color themes. The selection persists in the browser independently of light/dark mode; Blue uses the HeroUI default palette with blue Direct, violet Indirect, and neutral gray Unrelated labels.
- FeedMeDaily's original folded-paper and RSS logo now uses black and white, shared by the Web header, favicon, README, tray, and packaged app icons.
- Windows desktop and Start menu shortcuts now explicitly use the app icon, as does the uninstall entry, instead of inheriting the tray executable's generic icon.
- Protected feeds now first reuse their WebView2 session in the background without opening a window. A persistent challenge or stalled capture reveals the verification window automatically; explicitly reopening it still shows it immediately.
- Opening or refreshing a large reading library takes less time to retrieve the latest classifications and library update timestamp.

### Fixed

- Protected-feed verification now recognizes when the verification window cannot connect to a publisher, for example because the system proxy cannot reach it, and automatically retries with a direct connection using a separate browser profile for that path. The verification log records the WebView2 error status, and Dashboard reports the connection problem instead of waiting for a Cloudflare check that never appears.
- The verification window now closes on its own after a Cloudflare check completes. The verifier no longer restarts a navigation that the check is already reloading, reads the feed from the page when the response body is unavailable, and no longer mistakes a response the browser cannot display for a connection problem.

## 0.7.2 (2026-11-01)

Changes since `0.7.1`:

### Fixed

- Applying a Profile proposal now keeps feedback open until reclassification confirms its relevance and optional topic corrections. Unfulfilled corrections remain in the Open feedback queue for subsequent proposals.

- Profile proposal generation, repair, and validation now retry correctable model-output schema errors once with the validation details, including unsupported sections or operations, missing required text, empty changes, and unknown topic references. Corrected proposals still pass the existing boundary and safety checks before they can be saved.
- Safety-rejected profile proposals now appear as warnings with blocking issues and required fixes instead of a success message without details.

## 0.7.1 (2026-09-29)

Changes since `0.7.0`:

### Added

- RSC issue-alert emails delivered through kill-the-news RSS now expand into individual DOI-linked papers with per-email journal names; account and confirmation messages are ignored.
- Added backend support for email alert feeds. Private feed addresses stay in secret settings and are never shown in API responses, logs, or backups; targeted sync uses a stable email-source identity instead of the URL.

### Fixed

- Onboarding now recognizes configured classifier API keys after settings load, so the default classifier and save actions become available without re-entering the key.
- Onboarding now accepts one newly entered provider API key for both models from that provider; saving DeepSeek Flash with Pro selected for Profile no longer reports that Pro lacks a key.
- Onboarding and Model settings now preserve saved classifier enablement and the saved Profile default when loading provider keys; saving another provider no longer silently re-enables disabled models or switches the Profile model.
- Onboarding no longer keeps previously enabled classifier models whose provider keys are now missing in the editable draft, so entering one working provider key unlocks save and profile generation instead of remaining blocked by unrelated stale selections.
- The Profile model selector now matches the classifier selector when no provider key is available: it stays empty and disabled with a clear warning instead of showing an unusable saved model.
- Feed sync now retries feeds that failed on transient transport errors (DNS lookup failures such as "no such host", timeouts, dropped connections) in up to two end-of-run passes about 10s and 30s later, so a brief resolver outage no longer drops a journal's papers for the whole day. HTTP status failures, challenge verification, and parse errors keep their existing behavior.

### Changed

- Installer completion now offers a checked launch of the tray and Web UI; desktop and Start Menu shortcuts start the tray when needed or open the Web UI through an existing tray.
- Fresh installs now enable daily sync at 09:00 local time by default; existing saved schedules remain unchanged.
- Hid new email subscriptions from the Feeds UI while the feature is being stabilized; existing email subscriptions remain visible and removable. Added a clear button to the journal catalog search and aligned it with the publisher filter.
- Removed the obsolete Profile base URL and Profile model inputs from onboarding Advanced Settings; the model selector remains the place to choose the Profile model.
- The targeted-sync feed picker lists selected journals as removable chips with a "Clear selection" action, and its search box gained a clear button.
- The database cleanup Stop button now sits beside Run cleanup instead of below the panel.
- The reader's journal filter list shows roughly twice as many journals before scrolling.

## 0.7.0 (2026-09-26)

Changes since `0.6.2`:

### Added

- Classification and Profile generation share one fixed eight-model catalog, including Flash and Pro-tier options; legacy DeepSeek-only profile settings still work as a migration fallback.
- The Web UI now checks for application updates automatically when it opens or reloads, and announces an available version in the shared message bar.
- Added a cancellable Database cleanup job for all unclassified papers. It removes only exact URL/DOI duplicate copies, repairs explicit DOI mismatches while retaining the article, creates a SQLite backup before mutation, and places title-only or uncertain cases in a persistent manual-review queue.
- Added a canonical journal identity across reader surfaces, generated from verified sci-rss-list entries while preserving original bibliographic fields. A single-journal feed uses the canonical name mapped from its exact URL; only cross-journal aggregate feeds prefer article-level journal metadata. Volume/issue cleanup is a fallback when no applicable URL mapping exists. Release builds refresh the source-derived catalog, and runtime report reads remain offline. bioRxiv and medRxiv subject-collection labels use canonical platform-and-discipline names while keeping categories distinct. Custom reclassification can target selected journals and inclusive local first-seen dates; it previews matching/classification counts and rechecks a paper-ID fingerprint before launch.
- Added downloadable work-data backup ZIPs with the SQLite database, profile, subscriptions, checksums, manifest, and restore instructions. Backup runs as a pipeline job and excludes credentials and application settings.
- Simplified model setup by removing duplicate per-model credential lists. Settings and onboarding show separate classifier and Profile default selectors above one API key and connection-test row per provider; one provider key enables that provider's models for both roles.

### Changed

- Classifier requests now have a 60-second first-attempt timeout and a 120-second timeout for the single retry. The retry limit remains two attempts, and canceling the parent job still cancels the active request or retry wait.
- Replaced MiMo-V2.5 with MiMo-V2.6-Flash and MiMo-V2.6-Pro in the shared model catalog; both are selectable for classification and Profile generation. Saved V2.5 IDs migrate to their V2.6 equivalents. Added current MiMo V2.6 rate snapshots: Flash at cache hit/input/output ¥0.02/¥1/¥2 and Pro at ¥0.025/¥3/¥6 per 1M tokens.
- Clarified the Local app actions: `Save app settings` now sits beside the host/port fields, while work-data backup creation and ZIP download are presented as a separate section.
- Updated built-in pricing for the newer Profile models: added GLM-5.3 and qwen3.8-max-0902 rate cards and normalized OpenAI-style cached-token usage for Zhipu and DashScope. DeepSeek V4 Pro keeps Pro pricing after the provider withdrew its planned Flash-price routing.
- Profile generation requests now adapt to each provider's thinking contract instead of sending DeepSeek's shape everywhere: DeepSeek and Qwen pin `reasoning_effort=low`, GLM-5.3 (which always thinks) pins the same low level and never receives a disabled toggle, and MiMo's thinking budget rises to 16384 tokens because its default-depth reasoning alone exceeds the old budget — with thinking enabled, every provider now completes its real reasoning instead of silently falling back to thinking-off. Thinking-enabled profile calls wait up to 300 seconds instead of 60. Provider responses log `finish_reason` and reasoning-token counts, and topic labels that models illegally attach to unrelated or scope changes are stripped instead of failing the whole proposal.
- Replaced the Dashboard's unclassified-paper reclassification button with the database cleanup workflow. The existing reclassification API scope remains available for compatibility; cleanup now pauses bulk classification while manual reviews remain, lets title-duplicate reviews choose either Item A or Item B to delete, gives DOI conflicts a DOI-only review with no article-delete action, keeps retained decisions unclassified for the next batch, removes the defer action, and presents the cleanup section at the bottom of Dashboard with clickable DOI links.

### Fixed

- Paper-specific sync warnings, classification errors, feedback records, reconciliation items, cleanup reviews, and confirmations now show the RSS title and article URL. DOI key-collision warnings identify both conflicting records.
- Fixed a database-cleanup deadlock: when a review's matched article was deleted by an exact-duplicate removal or another review decision, the remaining review stayed pending with no actionable button and paused bulk classification forever. Reviews that reference a deleted paper now close automatically, already-broken reviews are repaired at startup, and the next cleanup run rebuilds an actionable review against a surviving article.
- Keeping a title-duplicate review no longer produces a mirrored review for the other article on the next cleanup run. Reviews are now keyed per article pair, so one decision covers both scan directions and classification resumes without a redundant second decision.
- Database-cleanup backup snapshots (`literature.sqlite.pre-cleanup-*`) are now pruned to the newest ten so per-decision backups no longer accumulate without bound.
- The Dashboard's cleanup section now disables its actions while a sync or reclassification job is running, matching the backend pipeline lock instead of surfacing a conflict error after clicking.
- Fixed cleanup review classification for title variants such as `Inside Back Cover`: normalized-title matches remain duplicate reviews instead of being mislabeled as DOI conflicts. DOI-conflict reviews are reserved for exact duplicate relations whose titles do not match, and the two review items now render side by side on wider screens.
- Fixed Windows installer updates failing when FeedMeDaily was running: the installer now prompts before closing the app, uses a temporary shutdown helper, and waits for both processes before replacing packaged files.
- Fixed syncs failing with `repairing the paper DOI would collide with another paper key` and reporting all-zero results. Publisher RSS titles render subscripts with a space (`CO 2`, `CsPbBr 3`) while Crossref and OpenAlex omit it (`CO2`, `CsPbBr3`), so the DOI was judged mismatched, discarded, and its publisher-URL key repair collided with an earlier URL-keyed copy of the same article. Title validation now ignores whitespace, and a repair that still cannot take the URL key is reported as a job warning instead of aborting the whole sync, so the remaining papers are still classified.
- Duplicate removal during database cleanup now leaves a usable identity behind: when the deleted copy's DOI came in with its feed item (`doi:`-keyed row), the retained article takes that DOI over and adopts the `doi:`-based `paper_key` when the key is free, so the next fetch resolves to the surviving row instead of inserting a fresh duplicate and repeating the cleanup-and-resync cycle. A DOI that enrichment guessed later by title search is not handed over, because the feed entry for that article carries no DOI and the next fetch reaches the retained row by its URL key anyway.
- Failed jobs now keep the partial result and warnings they produced before the error instead of reporting zeros. A sync that fetched 47 feeds and enriched most of its batch before failing shows its real counters and its warning list on the Dashboard's failed activity card, which previously displayed 0 for everything and hid both the completed work and the warnings.
- Fixed protected feeds failing a sync even though verification had just captured their XML. A warm host profile resolves the Cloudflare challenge without human input, so the verifier window finishes in roughly half a second and exits; the launcher read that fast exit as "failed to open the verification browser" and reported the window's own WebView2 log line as the error, and the fetch then discarded the XML the callback had already delivered. A quick exit now counts as success whenever the callback delivered XML, captured XML is kept even when a warning rides along, and a window that really exits without XML reports a readable reason instead of raw stderr. Targeting a single protected feed no longer turns into a `0`-fetched failed sync, and full syncs no longer drop those feeds' papers silently.

## 0.6.2 (2026-09-10)

Changes since `0.6.1`:

### Changed

- Replaced the DeepSeek classifier call name with `deepseek-flash`, which serves V4.1 Flash; saved `deepseek-v4-flash` and V4.1 beta aliases continue to resolve to the supported model.
- Updated DeepSeek Flash pricing effective 2026-09-10 and GLM-5.3-Flash pricing after its promotion ended. The release also scheduled DeepSeek V4 Pro to move to Flash pricing on 2026-09-14 based on the provider's initial announcement; the provider withdrew that plan, and the 0.7.0 entry below records the correction.
- Removed editable model pricing from Settings and environment configuration. Built-in provider rates now apply, and startup removes legacy local price overrides while preserving historical usage snapshots.

### Fixed

- Repaired usage-ledger rows whose saved price snapshots had been superseded by the official DeepSeek or GLM price changes.

## 0.6.1 (2026-09-08)

Changes since `0.6.0`:

### Added

- Added user-defined topics for related papers. The profile now carries a topic registry, and each direct/indirect rule can be tagged with at most one topic in the Profile editor; the classifier assigns each related paper at most one topic in the same call, and papers that fit no tagged rule stay unassigned. Stored classifications distinguish "no topic decision recorded" from "processed but nothing fits", so renaming a topic is a pure display change while deletions leave papers unassigned until reclassification.
- Added topic support to `Mark wrong`: the feedback modal offers the current topic registry plus "no topic", can create a new registry topic inline, and records topic corrections alongside relevance corrections so the next profile proposal can retag or add topics.
- Added feedback-correction reconciliation to reclassification jobs. When a reclassify job finishes it compares the papers' latest classifications against the recorded corrections — proposal-apply jobs check the feedback that apply just consumed, manual runs check still-open feedback — and the job result reports how many corrections were fulfilled (`Feedback corrections fulfilled: n of m`) with a Dashboard breakdown listing unfulfilled ones (paper, corrected value, current value). Unfulfilled feedback stays open for the next proposal.
- Added a `Topic backfill` reclassification range in Dashboard. It runs a topic-only pass over related papers that have no topic yet — relevance decisions are kept, only topics are assigned — as a cancellable background job with a paper-count preview before it starts.
- Added a topic filter to the review sidebar as a single-select dropdown (`All`, `Unassigned`, `Not processed`, and registry topics) and a neutral topic chip on paper cards. `/api/report/latest` now carries the topic registry snapshot and per-topic counts so filtering needs no extra request.

### Fixed

- Merged ACS journal `advanceAccess` aliases and Cell volume/issue names into single review journal filters. Filtering, journal sorting, and search share the aliases while original metadata, stored papers, and existing API formats remain unchanged; no migration or reclassification is required.
- Fixed deleting a topic shifting or clearing other rules' topic assignments, including topics added in the current unsaved profile draft.
- Fixed profile rule rewrites silently clearing existing topic tags when the proposal does not request a topic change. Ambiguous merges across different topics now require an explicit target.
- Fixed saving feedback after its corrected topic was deleted: the submitted topic now matches the displayed `No topic` selection.

- Simplified the reading workspace: removed duplicate sidebar counts, retained classification counts in the center tabs, and removed the footer. App exit, version/update details, and directory shortcuts live in Settings → App.

- Reduced Zotero collection loading and connection-test requests by fetching the library's collections in pages and rebuilding parent paths locally, instead of querying every folder separately. Fixed long metadata URLs overflowing the save dialog, kept tall dialogs scrollable within the viewport, and aligned dropdown option highlights with the shared 8px radius.

- Unified button, field, and card corners and aligned HeroUI surfaces with the app palette in both themes. Paper cards now prioritize titles with quieter classification metadata; paper details use a two-column action group with a clearer `Open article` label, emphasize saving to Zotero, and read authors and abstracts in one scrolling surface. Topic status labels in the reading workspace now consistently use English.

- Fixed saved topic corrections disappearing from the `Mark wrong` modal. The topic dropdown used to pre-fill from the paper's current classification, so reopening a paper whose topic had just been corrected showed `No topic` again; it now pre-fills the pending open feedback's correction first, and paper cards show the pending correction as `original -> corrected` on the topic chip, mirroring the `Feedback -> ...` relevance chip. Explicitly choosing `No topic` is stored as a sentinel so that choice also survives reopening instead of looking like no topic opinion was recorded.
- Fixed supported official-provider cost estimates when a response omits cache-token details by conservatively pricing the unclassified input as a cache miss. Existing unavailable single-model rows with one saved price snapshot are repaired on startup without guessing across mixed models or rate tiers.
- Fixed metadata enrichment adopting mismatched DOIs. When a paper has no DOI, enrichment now searches OpenAlex with the title, checks up to five candidates, and only accepts a record whose title and publication date both match the paper; DOI lookups are validated the same way through Crossref. A record failing either check is rejected, so papers link through their publisher URL instead of an unrelated older article. This also stops the daily enrichment from inserting duplicate unclassified rows for papers that were already classified.
- Fixed enrichment write-back to upsert under the paper's stored `paper_key` instead of recomputing the key after a DOI was filled in, which had been splitting the same article into a second row whose classification never completed.

### Changed

- Pending-correction chips on paper cards (`Feedback -> ...` and the topic `original -> corrected` chip) now show only while the latest classification still differs from the recorded correction. Once a reclassification produces the corrected value the chip disappears instead of lingering until the feedback is consumed; the Dashboard reconciliation report carries the fulfilled/unfulfilled picture afterwards.
- Profile saves now reclassify only papers whose feedback is still open (not yet consumed by an applied proposal). Previously the feedback reclassification triggered by a manual profile save selected every paper ever linked to feedback, including corrections that had already been applied, so each save re-ran the full historical set instead of the handful of pending corrections.
- Renamed the review detail panel's `DOI link` button to `Link`. It opens the DOI when present, falls back to the publisher URL from the feed when the DOI is missing, and hides when neither exists.

## 0.6.0 (2026-08-30)

Changes since `0.5.0`:

### Added

- Added an Advanced Model setting that enables only the lowest supported classifier thinking level. GLM remains fixed at low; DeepSeek and MiMo automatically receive a 4096 completion-token floor while thinking to prevent reasoning-only truncated responses.
- Added a fixed multi-classifier model manager for DeepSeek V4 Flash, Zhipu GLM-5.3-Flash, Qwen3.8-Flash, and MiMo-V2.5. Onboarding and Settings → Model now provide compact per-model key rows, a key-aware default classifier, and background connection tests.
- Added structured classifier configuration migration from legacy `SCIRSS_CLASSIFIER_*` variables, source `.env` and release secure-store support, key retention when disabling a model, and explicit key clearing.
- Added per-job DeepSeek and GLM usage and estimated CNY cost tracking for sync, reclassify, initial Profile generation, and Profile proposals. Dashboard shows the latest job cost plus a persisted three-day usage table; unknown models, non-official endpoints, and missing usage remain explicitly unavailable.
- Added manual DeepSeek Flash/Pro peak/off-peak and GLM-5.3-Flash token pricing controls to Settings → Model. GLM defaults to the official 50% promotional rates published on 2026-08-28; saved prices apply only to subsequently started jobs.

### Changed

- Reworked Dashboard reclassification into five explicit ranges—today, feedback-linked papers, all papers, a newest-first custom quantity bounded by the live database paper count, or all papers without any classification record—and added a separate confirmation button before a job starts. The Dashboard previews how many papers in the selected range are already classified versus unclassified before confirming, and active reclassification jobs expose a `Stop reclassification` action that keeps already completed batches.
- Applied profile proposals now reclassify their linked feedback papers as a cancellable background job instead of blocking the apply request, and the apply response includes the launched job. When a sync or another reclassification is already classifying, the job waits in `queued` status and starts automatically once the pipeline frees.
- Sync and reclassification now share a pipeline lock so only one classification job runs at a time: manual launches reject with `409` while a sync or reclassification is active, and the Dashboard cross-disables Sync and Reclassify accordingly.
- Cancelled sync jobs now keep their partial summary (fetched, inserted, updated, classified counts plus warnings), so the Dashboard activity panel shows how much work completed before the stop instead of all zeros.
- Simplified the Settings drawer around a stable sidebar and document-style pages. Dashboard now prioritizes active work and progressively reveals targeted sync, reclassification, and usage; Feeds uses a cancellable local draft and danger-styled removal; Profile always shows its open feedback count without blocking zero-feedback proposal generation; Model hides tuning and pricing behind Advanced while saving once; App keeps update/runtime information visible near the top and presents Zotero, scheduled sync, and local settings as separate panels using the same soft-surface Disclosure style as the rest of Settings. Scheduled sync now keeps only its last-run timestamp instead of a separate technical details panel.
- Changed new daily sync schedules from `10:00` to local time `12:30`, which is in DeepSeek's current midday off-peak window on China Standard Time, while preserving existing saved schedules.
- Reduced the default classifier batch size from 10 to 5 and kept classifier thinking disabled by default.
- Changed classifier requests to use provider adapters: DeepSeek V4 Flash and MiMo-V2.5 disable thinking with `thinking.type=disabled`; Qwen3.8-Flash disables it with `reasoning_effort=none`; GLM-5.3-Flash always enables thinking with `reasoning_effort=low` and deterministic sampling. Managed providers do not use the generic thinking fallback or cross-provider fallback. Jobs snapshot the selected classifier model when queued.
- Simplified model settings by deriving available classifiers from configured keys, using the shared filter-style dropdown, compacting each provider to one key/test row, and merging classifier and tuning saves into one top action.
- Removed `decision_trace` and `recommended_action` from the classifier model output contract while retaining concise reasons; recommended actions are now derived deterministically from relevance labels for API and database compatibility.
- Prevented duplicate manual sync launches: repeated Dashboard, tray, or API requests now reuse the queued, running, or verification-blocked sync job, and Dashboard disables Sync until it finishes.
- Added a Dashboard/API `Stop sync` action. Active sync jobs now propagate cancellation through feed fetching, LLM requests, retry waits, and protected-feed verification, then finish with a `cancelled` status without rolling back already persisted data.

### Fixed

- Fixed DeepSeek job cost estimates after the August pricing change by applying the current Flash/Pro rates per successful response with Beijing-time weekday peak/off-peak tiers. Weekends now always use off-peak prices. Existing databases run narrowly scoped repairs for the old-price snapshot and weekend rows previously mispriced as peak, without rewriting other history.

## 0.5.0 (2026-07-09)

Changes since `0.4.0`:

### Added

- Added a Dashboard targeted sync control so selected RSS feeds can be refreshed without running a full manual sync.
- Added a review-list action to mark the selected paper and all visible papers above it as read.
- Expanded the bundled RSS feed catalog with additional publisher and journal feeds.

### Fixed

- Fixed Zotero collection loading for large libraries, added folder-depth display in the save picker, and improved saved item author/date metadata.
- Fixed PNAS/RSS author parsing so affiliation text is no longer stored as authors, and kept the paper detail actions visible when metadata is unusually long.
- Moved paper detail authors into their own scrollable block so long author lists do not crowd the abstract.
- Fixed the detail panel read action so a read paper can be marked unread again.
- Fixed review-list selection changes so the newly selected paper scrolls into view after read actions update the visible list.
- Simplified the feed subscriptions section so saved feeds default to a compact read-only list with editing tucked behind an Edit button.
- Fixed Settings drawer and checkbox interactions so opening Settings or selecting lower list items no longer scrolls the underlying review page or jumps the drawer unexpectedly.
- Unified form control radius across inputs, selects, select popovers, and checkbox controls for a more consistent UI.

## 0.4.0 (2026-07-06)

Changes since `0.3.4`:

### Changed

- Reworked the Settings drawer into Dashboard, Feeds, Profile, Model, and App pages so sync jobs, feed editing, profile review, model credentials, and app/runtime settings are no longer crowded into one config surface.
- Refined Settings spacing and status layout: Dashboard now groups runtime/update metadata, shows latest sync results and warnings in a structured block, Feeds uses stable editable rows, and Profile rule editing uses one multiline editor per rule class.
- Unified Web form controls around HeroUI components for more consistent inputs, selects, textareas, and checkboxes.
- Added a publisher-grouped RSS catalog to Settings > Feeds, with release builds refreshing the bundled catalog from `yyngfive/sci-rss-list`.
- Fixed the active profile path at `data/classification_profile.json` and removed the profile-path setting from local configuration.

### Fixed

- Changed protected-feed sync recovery to continue inside the same feed-fetch pass after host verification, so verified publishers no longer make the progress loop restart from feed 1 or refetch already completed feeds.
- Fixed the protected-feed verifier so ACS/other same-host feeds continue after a human Cloudflare check even when WebView2 lands on the first XML page without delivering the response body event.
- Fixed intermittent ChemRxiv verifier stalls by retrying failed protected-feed navigations automatically instead of requiring repeated manual refreshes.
- Reduced the protected-feed verification wait from 20 minutes to 10 minutes before skipping a feed and continuing the sync.

## 0.3.4 (2026-07-01)

Changes since `0.3.3`:

### Changed

- Removed the deprecated C# protected-feed verifier source now that the Go native verifier is the maintained build and runtime path.

### Added

- Added review workflow controls for filtering Mark wrong feedback, selecting multiple journals, sorting by date/journal/confidence, and marking the current visible result set as read.

### Fixed

- Restored the release `update.json` asset generation so older installed clients that still read the GitHub Releases `latest/download/update.json` URL can receive update notifications after the DNS TXT update flow is adopted.
- Improved classifier stability so transient LLM request failures, malformed JSON responses, and title-translation failures no longer waste an otherwise successful sync. Failed classifier batches now retry and then fall back to single-paper classification where possible.
- Fixed profile feedback reclassification semantics so applying a proposal only consumes accepted feedback, rejected feedback remains available, and manual profile saves automatically start a feedback-paper reclassification job.
- Fixed the Web status bar's `Open Data`, `Open Logs`, and `Open Install` buttons so local folders use the same Windows ShellExecute path as the tray menu instead of the less reliable URL file handler path.
- Fixed abstract image rendering for publisher feeds that provide relative/protocol-relative URLs or require article-page referrers, and removed the duplicate abstract-images dropdown from the paper detail panel.
- Fixed Web scheduler saves targeting the wrong tray instance by scoping tray mutexes and reload notifications to the current config directory.

## 0.3.3 (2026-06-21)

Changes since `0.3.2`:

### Changed

- Changed protected-feed recovery from an ACS-only path into a host-scoped verification session model for all challenge-gated publishers. Protected feeds now reuse one persistent host session per site, so later feeds on the same host can ride the same verified state within a run and across later runs.
- Renamed and moved the native protected-feed helper from the ACS-specific `tools/FeedMeDailyACSVerifier` project to the runtime component project `native/FeedMeDailyProtectedVerifier`, with release builds now packaging it under `FeedMeDailyProtectedVerifier`.
- Migrated the protected-feed verifier runtime from the C# helper to a Go native WebView2 helper while keeping the packaged binary path and callback protocol unchanged. Source and release builds no longer require the .NET SDK for the default protected-feed verifier, and the old Wails verifier is no longer built or packaged.
- Removed the legacy Python backend package and old pytest suite now that the Go tray plus Go backend service are the maintained runtime path.
- Changed packaged update checks to read the fixed DNS TXT record `feedmedaily-update.stassenger.top` instead of a configurable JSON manifest URL.

### Added

- Added a native WebView2 protected-feed helper as the default verifier path for protected hosts. It can keep one persistent host profile, capture multiple same-host feed XML documents in one session, and hand those XML bodies back to the existing Go sync pipeline without switching to the normal Go HTTP client mid-verification.
- Added a standalone `Save Settings` action to first-run onboarding, so users can save LLM, Zotero, and local settings before generating the initial profile.
- Added a PowerShell release helper that updates the DNS TXT release record through Aliyun OpenAPI without requiring the Aliyun CLI.

### Fixed

- Fixed first-run release onboarding so saving a shared DeepSeek/API key refreshes the running backend settings immediately. Initial profile generation now sees the just-saved `SCIRSS_PROFILE_API_KEY` without requiring an app restart.
- Fixed source-mode duplicate verifier launches so one `verification_id` can no longer start multiple helper processes for the same protected host. Duplicate callbacks are now acknowledged and ignored cleanly instead of generating follow-up `404` noise after the first successful XML capture.
- Fixed native verifier stalls so a protected-feed helper that cannot capture XML reports `needs_user` after a short watchdog interval, writes its own diagnostic log under `logs/protected-verifier/`, and is terminated by the backend if the verification request eventually times out.
- Fixed the admin `Reopen Verification Window` action so stale protected-feed verifier process records are cleared before relaunching, and the backend now launches the visible WinForms/WebView2 verifier window instead of accidentally applying hidden-window launcher settings to the verifier process itself.
## 0.3.2 (2026-06-15)

Changes since `0.3.1`:

### Changed

- Replaced the old first-run onboarding page with the new compact onboarding flow. First-run setup now uses split basic/advanced settings, a shared LLM API key with optional per-role overrides, and an editable initial profile review before acceptance.
- Changed onboarding acceptance so accepting the initial proposal now applies it and immediately saves the user's edited draft as the live classification profile.
- Added manual `Check for updates` actions in Settings and the footer status bar so release builds can force-refresh the update manifest on demand, while keeping the normal background update check cached.
- Changed paper classification to apply unrelated exclusions before direct and indirect rules, with a non-persisted decision trace in the model response contract to reduce false-positive indirect matches from surface profile terms.
- Changed protected-feed verification to keep the current Wails/WebView verifier as the first path for auto-drop-to-XML feeds, while adding a system-browser plus manual XML fallback for Cloudflare human-verification loops such as recent ACS RSS challenges.

### Fixed

- Fixed source-mode tray startup so `.env` or environment-based `SCIRSS_SERVER_HOST` and `SCIRSS_SERVER_PORT` values are respected when launching the local backend.
- Fixed the then-configurable release-mode update manifest setting so saved changes took effect immediately without restarting the local service.
- Fixed Windows external URL opening so feed links with query parameters like `&feed=rss&jc=jacsat` are opened intact instead of being truncated before the default browser receives them.

### Added

- Added a protected-feed browser fallback flow in Settings: users can now reopen the in-app verifier, open the protected feed in their normal browser, and manually submit the final RSS/Atom/RDF XML back into the paused sync job without restarting the whole run.
- Added host-scoped persistent WebView2 verifier profiles under local app data so Cloudflare-style human-verification state can survive across protected-feed retries instead of starting from a blank temporary browser session every time.

## 0.3.1 (2026-06-03)

Changes since `0.3.0`:

### Changed

- Changed feedback-driven profile proposal review to a git-style compact diff flow with per-change accept/reject controls, section-level change summaries, and explicit compactness signals so profile edits are easier to scan and less likely to hide rule growth.
- Tightened the feedback-driven profile proposal prompt to favor reason-first abstraction, broader rewrite/merge compaction, and clearer rejection of object-level rule sprawl; added review warnings for newly added rules that still look overly specific.
- Further tightened feedback-driven proposal generation so conflicting old rules must be rewritten or removed, merge/add duplicates are discouraged, and merged rules are expected to preserve important boundary coverage. Classification now uses only scope plus relevance rules, without few-shot examples, to reduce broad-example bias.
- Simplified profile maintenance to focus only on scope plus relevance rules: the current editor now uses row-based rule lists, tags/examples are cleared from new saves and proposals, and profile proposal generation can run in maintenance mode even when there is no open feedback.
- Added structured background-job progress reporting for sync, reclassify, and profile-generation flows. The UI now shows feed-by-feed fetch status, metadata/classification completion percentages, and step-based profile generation progress without adding a separate progress-bar UI.
- Changed the local API server to keep a long-lived SQLite store open across requests, batch-build `/api/report/latest`, and reuse a short-lived cached app-update status instead of repeatedly reopening the database or rechecking the remote manifest on every page load.

### Fixed

- Reduced homepage wait time for larger libraries by replacing the report page's earlier N+1 SQLite read pattern with indexed batch queries for the latest classification, feedback, and Zotero state per paper.
- Fixed the review app's first-screen loading flow so the paper card list no longer waits for update checks, scheduler state, settings, proposals, or feedback requests before it starts loading. Those admin/status requests now hydrate in the background.
- Fixed SQLite lock regressions introduced by the first long-lived-store refactor by separating the local API server into read and write store roles and enabling WAL plus busy-timeout pragmas for better local concurrency.
- Fixed review-side `Mark as read` and feedback mutations so they no longer block on a full report refresh, and removed the remaining post-read card-list flicker by committing reconcile report data and local read overrides in the same UI update.

## 0.3.0 (2026-05-25)

Changes since `0.2.1`:

### Added

- Added a Windows-only Wails verification window for Cloudflare-protected feeds. Protected RSS jobs can now pause for manual verification, capture RDF/XML directly inside that dedicated WebView2 session, and resume the same run after the verifier posts the captured feed back to the local backend.
- Added dedicated verifier-side local logging for protected-feed verification sessions, so release builds now record verifier startup, XML capture, backend callback, close-phase, and process-exit diagnostics in the user log directory.

### Fixed

- Restored Nature-family RSS ingestion after upstream feeds switched to RSS 1.0 / RDF roots such as `rdf:RDF`. The Go feed parser now accepts RDF-backed RSS feeds, keeps the existing RSS normalization path, and preserves multiple `dc:creator` authors instead of only the first author.
- Fixed the review sidebar `Last Update` label so it no longer changes on page refresh or job polling. The UI now shows the latest real feed refresh timestamp derived from stored paper fetch metadata, rather than the time when `/api/report/latest` was read.
- Hardened RSS fetching against intermittent upstream blocking by adding richer request headers, limited retry handling for `403`/`429`/`5xx`, and challenge-page detection without relying on the old Windows-only platform fetch fallback.
- Improved RSS metadata extraction across publisher-specific feeds, including bioRxiv author parsing, ACS TOC graphic fallback, and detailed Elsevier/ScienceDirect `description` parsing for author/date/source metadata.
- Fixed protected-feed verifier callback handling so duplicate XML callbacks are ignored cleanly, HTML-wrapped XML previews no longer fall through as unsupported `html` roots, and release-mode verifier windows now close reliably even when WebView2 does not perform a clean shutdown on its own.

### Changed

- Refactored the Go feed pipeline into layered fetch client, generic parser, and small publisher-extractor stages, and moved OpenAlex/Crossref back to a dedicated metadata-enrich layer.
- Changed metadata enrichment so already-complete RSS entries no longer trigger routine OpenAlex/Crossref lookups; external metadata is now requested only when DOI, authors, journal, or usable abstract content is missing.
- Changed admin run-job behavior so Cloudflare-protected feeds can move into a `waiting_for_user` state instead of failing immediately when manual verification is required.
- Replaced the earlier experimental Edge/C# verification helpers with a single Go-built verifier binary, and wired source builds, release packaging, and installer output to include `FeedMeDailyVerifier.exe`.
- Changed the protected-feed recovery flow so the verifier window now opens automatically, captures feed XML automatically when the protected page resolves, and lets the run continue with a fetch warning if verification never returns usable XML instead of forcing the whole job to fail.
- Changed `feedmedailyd` back into a daemon-only service entrypoint. Manual sync now consistently runs through the daemon job API instead of mixing command-mode and background-job paths.
- Added a Linux source-mode helper script for `serve`, `open`, `sync`, and `paths`, and aligned scheduler guidance around using that script with `cron` instead of direct daemon command flags.

## 0.2.1 (2026-05-21)

Changes since `0.2.0`:

### Changed

- Classification no longer emits paper-level `topic_tags`. The current Go classification path focuses on relevance, confidence, reason, recommended action, and translated titles.
- Classifier and profile-model requests now retry once with `thinking=disabled` when provider thinking/reasoning mode fails with timeout or gateway-style errors.

### Fixed

- Hardened Windows tray recovery after resume by moving tray refresh and balloon updates onto the UI thread, adding tray icon re-registration safeguards, and covering the behavior with Windows tray tests.

## 0.2.0 (2026-05-17)

Changes since `0.1.3`:

### Added

- Added the Go backend service `feedmedailyd` as the primary local app/API runtime.
- Added Go implementations for report, feedback, profile proposal, reclassify, admin jobs, Zotero collection listing, and Zotero save flows.
- Added editable local configuration support for classifier/profile/Zotero settings in the app.
- Added a detailed Go manual regression checklist and a UI click checklist for release verification.

### Changed

- Migrated the production runtime from the legacy Python-first backend path to a Go tray plus Go backend service architecture.
- Moved `Run Sync Now` and the daily fetch/classify pipeline onto the Go runtime, including feed fetch, metadata enrichment, classification, and report refresh.
- Switched runtime logging to readable daily `.log` files with richer feed, metadata, classifier, profile, Zotero, and job traces.
- Refreshed FeedMeDaily branding assets, favicons, release packaging, and installer wiring around the Go runtime.

### Fixed

- Improved tray launch UX, including tray-managed backend startup and reduced command-window flashing in the new Go runtime path.
- Fixed onboarding so the generated initial profile proposal refreshes back into the UI correctly.
- Fixed in-progress job message handling so current job state is preserved more consistently in the UI.
- Fixed several Go migration regressions in tray behavior, release runtime wiring, and RSS parsing.
