import {CustomReclassifyForm} from "./CustomReclassifyForm";
import {SelectField} from "../../shared/components/SelectField";
import type {CustomReclassifyRequest} from "../../api/client";
import {Button, Chip, Spinner} from "@heroui/react";
import React from "react";

import {relevanceLabel} from "../../app/constants";
import {fetchLLMUsage, fetchReclassifyOptions, type CleanupReviewDecision, type ReclassifyOptions, type ReclassifyScope} from "../../api/client";
import {CheckboxRow, TextAreaField, TextInputField} from "../../shared/components/FormFields";
import type {FeedSubscription, JobInfo, LLMUsageRecord, LLMUsageSummary, ReclassifyReconciliation} from "../../shared/types";
import {AdminDisclosure} from "./AdminDisclosure";
import {UnclassifiedCleanupPanel} from "./UnclassifiedCleanupPanel";

function formatJobTime(value?: string | null) {
  if (!value || Number.isNaN(Date.parse(value))) {
    return "Not available";
  }
  return new Date(value).toLocaleString();
}

// 定向同步用稳定标识选择 feed：私有邮件源用 email:<source>，真实 URL 不进前端。
function syncFeedIdentity(feed: FeedSubscription) {
  return feed.email_source ? `email:${feed.email_source}` : feed.url.trim();
}

function jobResultNumber(job: JobInfo, key: string) {
  const value = job.result?.[key];
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function jobResultBoolean(job: JobInfo, key: string) {
  return job.result?.[key] === true ? "Yes" : "No";
}

function jobReconciliation(job: JobInfo): ReclassifyReconciliation | null {
  const value = job.result?.reconciliation;
  if (!value || typeof value !== "object") {
    return null;
  }
  const candidate = value as Partial<ReclassifyReconciliation>;
  if (
    typeof candidate.checked !== "number"
    || typeof candidate.fulfilled !== "number"
    || !Array.isArray(candidate.unfulfilled)
  ) {
    return null;
  }
  return candidate as ReclassifyReconciliation;
}

function jobResultErrors(job: JobInfo) {
  const value = job.result?.errors;
  return Array.isArray(value)
    ? value.filter((item): item is string => typeof item === "string" && item.trim().length > 0)
    : [];
}

function formatTokenCount(value: number) {
  return new Intl.NumberFormat().format(value);
}

function usageCostLabel(usage: Pick<LLMUsageSummary, "estimated_cost_cny" | "pricing_status">) {
  return usage.pricing_status === "estimated" && usage.estimated_cost_cny
    ? `Estimated ¥${usage.estimated_cost_cny}`
    : "Cost unavailable";
}

function LatestJobPanel({feeds, job}: {feeds: FeedSubscription[]; job: JobInfo}) {
  const feedNames = new Map(feeds.map((feed) => [feed.url.trim(), feed.journal.trim()]));
  const errors = jobResultErrors(job).map((value) => {
    const divider = value.indexOf(": ");
    const candidateURL = divider < 0 ? "" : value.slice(0, divider).trim();
    const isFeedWarning = /^https?:\/\/\S+$/i.test(candidateURL);
    const url = isFeedWarning ? candidateURL : "";
    return {
      detail: isFeedWarning ? value.slice(divider + 2).trim() : value.trim(),
      label: isFeedWarning ? feedNames.get(url) || url : "Other warning",
      url,
    };
  });
  // 重分类后的纠正对账：只有关联到 feedback 的作业才有这份结果。
  const reconciliation = job.job_type === "reclassify" ? jobReconciliation(job) : null;

  return (
    <div className="mt-3 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <p className="font-medium text-(--ink)">{job.job_type} · {job.status}</p>
        <div className="text-left text-muted sm:text-right">
          <p>Started: {formatJobTime(job.started_at)}</p>
          <p>Finished: {formatJobTime(job.finished_at)}</p>
        </div>
      </div>
      {job.llm_usage ? (
        <p className="mt-3 text-sm text-muted">
          {usageCostLabel(job.llm_usage)} · hit {formatTokenCount(job.llm_usage.prompt_cache_hit_tokens)} · miss {formatTokenCount(job.llm_usage.prompt_cache_miss_tokens)} · output {formatTokenCount(job.llm_usage.completion_tokens)}
        </p>
      ) : null}
      {job.job_type === "sync" ? (
        <dl className="mt-3 grid grid-cols-2 gap-x-6 gap-y-3 border-y border-(--line) py-3 text-muted sm:grid-cols-5">
          {(["fetched", "inserted", "updated", "classified"] as const).map((key) => (
            <div key={key}>
              <dt className="text-xs capitalize">{key}</dt>
              <dd className="mt-1 font-semibold text-(--ink)">{jobResultNumber(job, key)}</dd>
            </div>
          ))}
          <div>
            <dt className="text-xs">Warnings</dt>
            <dd className="mt-1 font-semibold text-(--ink)">{job.warning_count ?? errors.length}</dd>
          </div>
        </dl>
      ) : null}
      {job.job_type === "cleanup" ? (
        <dl className="mt-3 grid grid-cols-2 gap-x-6 gap-y-3 border-y border-(--line) py-3 text-muted sm:grid-cols-5">
          {(["scanned", "duplicate_groups", "deleted_duplicates", "repaired_doi", "reclassified", "needs_review"] as const).map((key) => (
            <div key={key}>
              <dt className="text-xs">{key.replaceAll("_", " ")}</dt>
              <dd className="mt-1 font-semibold text-(--ink)">{jobResultNumber(job, key)}</dd>
            </div>
          ))}
        </dl>
      ) : null}
      {job.job_type === "cleanup-review" ? (
        <dl className="mt-3 grid grid-cols-2 gap-x-6 gap-y-3 border-y border-(--line) py-3 text-muted sm:grid-cols-4">
          <div><dt className="text-xs">Decision</dt><dd className="mt-1 font-semibold text-(--ink)">{typeof job.result?.decision === "string" ? job.result.decision : "—"}</dd></div>
          <div><dt className="text-xs">Deleted</dt><dd className="mt-1 font-semibold text-(--ink)">{jobResultBoolean(job, "deleted")}</dd></div>
          <div><dt className="text-xs">DOI cleared</dt><dd className="mt-1 font-semibold text-(--ink)">{jobResultBoolean(job, "doi_cleared")}</dd></div>
          <div><dt className="text-xs">Queued for next batch</dt><dd className="mt-1 font-semibold text-(--ink)">{jobResultBoolean(job, "queued_for_classification")}</dd></div>
        </dl>
      ) : null}
      {reconciliation && reconciliation.checked > 0 ? (
        <div className="mt-3 border-y border-(--line) py-3">
          <p className="text-sm font-medium text-(--ink)">
            Feedback corrections: {reconciliation.fulfilled} of {reconciliation.checked} fulfilled.
          </p>
          {reconciliation.unfulfilled.length > 0 ? (
            <div className="mt-2"><AdminDisclosure title={`Unfulfilled corrections (${reconciliation.unfulfilled.length})`}>
              <div className="space-y-3">
                {reconciliation.unfulfilled.map((item) => (
                  <div key={item.feedback_id}>
                    <p className="font-medium text-(--ink)">{item.paper_title}</p>
                    <p className="break-all text-xs text-muted">RSS article URL: {item.paper_url || "Unavailable"}</p>
                    <p className="mt-1 leading-6 text-(--body)">
                      Corrected to {relevanceLabel[item.corrected_relevance as keyof typeof relevanceLabel] ?? item.corrected_relevance}
                      {item.corrected_topic ? ` · topic "${item.corrected_topic}"` : ""}; current is {relevanceLabel[item.current_relevance as keyof typeof relevanceLabel] ?? item.current_relevance}
                      {item.corrected_topic ? ` · topic "${item.current_topic}"` : ""}.
                    </p>
                  </div>
                ))}
              </div>
            </AdminDisclosure></div>
          ) : null}
        </div>
      ) : null}
      {job.error ? <p className="mt-3 break-words text-rose-700 [overflow-wrap:anywhere]">{job.error}</p> : null}
      {errors.length > 0 ? (
        <div className="mt-3"><AdminDisclosure title={`Warnings (${errors.length})`}>
          <div className="space-y-3 [overflow-wrap:anywhere]">{errors.map((item, index) => (
            <div key={`${item.url}-${index}`}>
              <p className="font-medium text-(--ink)">{item.label}</p>
              {item.url ? <p className="break-all text-xs text-muted">{item.url}</p> : null}
              <p className="mt-1 leading-6 text-(--body)">{item.detail}</p>
            </div>
          ))}</div>
        </AdminDisclosure></div>
      ) : job.message ? (
        <p className="mt-3 leading-6 text-(--body)">{job.message}</p>
      ) : null}
    </div>
  );
}

function VerificationPanel({
  job,
  onOpenInBrowser,
  onReopen,
  onSubmitXML,
  submitting,
  submitError,
  xml,
  onXMLChange,
}: {
  job: JobInfo;
  onOpenInBrowser: () => void;
  onReopen: () => void;
  onSubmitXML: () => void;
  submitting: boolean;
  submitError: string | null;
  xml: string;
  onXMLChange: (value: string) => void;
}) {
  // 连接失败时不会出现 Cloudflare 验证页，卡片必须说明这是代理或网络问题，而不是等待人机验证。
  const connectionError = job.verification_connection_error?.trim();
  return (
    <section className="rounded-md border border-amber-300/70 bg-amber-50 px-3 py-3 text-sm text-amber-950">
      <p className="font-semibold">
        {job.verification_journal?.trim() || "This feed"} {connectionError ? "could not be reached" : "needs manual verification"}
      </p>
      <p className="mt-1 leading-6">
        {connectionError
          ? "The verification window cannot connect to this host through the current proxy or network, so no Cloudflare check is shown. Reopen the window once the connection works, or open the feed in your browser and paste the RSS/XML here."
          : "If Cloudflare keeps looping, open the feed in your browser, finish the check, and paste the final RSS/XML here."}
      </p>
      <div className="mt-3 flex flex-wrap gap-2">
        <Button size="sm" variant="secondary" onPress={onReopen}>Reopen verification window</Button>
        <Button size="sm" variant="outline" onPress={onOpenInBrowser}>Open in browser</Button>
        {job.verification_feed_url ? (
          <code className="self-center break-all text-xs text-amber-900/80">{job.verification_feed_url}</code>
        ) : null}
      </div>
      <div className="mt-3 space-y-2">
        <label className="block text-xs font-semibold uppercase tracking-[0.14em] text-amber-900/80">
          Paste final RSS/XML
        </label>
        <TextAreaField
          hideLabel
          className="font-mono text-xs leading-5"
          label="Paste final RSS/XML"
          placeholder="Paste the raw RSS, Atom, or RDF XML source here."
          rows={8}
          value={xml}
          onChange={onXMLChange}
        />
        {submitError ? (
          <p className="text-sm leading-6 text-rose-700">{submitError}</p>
        ) : (
          <p className="text-xs leading-5 text-amber-900/80">
            The sync stays paused until valid XML is submitted or the job times out.
          </p>
        )}
        <Button isDisabled={submitting || !xml.trim()} size="sm" onPress={onSubmitXML}>
          <span className="inline-flex items-center gap-2">
            {submitting ? <Spinner color="current" size="sm" /> : null}
            Submit XML
          </span>
        </Button>
      </div>
    </section>
  );
}

export function DashboardTab({
  feeds,
  hasFeeds,
  jobs,
  onOpenVerificationInBrowser,
  onCleanup,
  onCleanupReview,
  onReclassify,
  onRunSync,
  onStopJob,
  onStartVerification,
  onSubmitVerificationXML,
  verificationSubmitting,
  verificationSubmitError,
}: {
  feeds: FeedSubscription[];
  hasFeeds: boolean;
  jobs: JobInfo[];
  onOpenVerificationInBrowser: (job: JobInfo) => void;
  onCleanup: () => Promise<void> | void;
  onCleanupReview: (reviewID: number, decision: CleanupReviewDecision) => Promise<void> | void;
  onReclassify: (scope: ReclassifyScope, limit?: number, custom?: CustomReclassifyRequest) => Promise<void> | void;
  onRunSync: (feedURLs?: string[]) => void;
  onStopJob: (jobID: string, jobType: "sync" | "reclassify" | "cleanup" | "cleanup-review") => Promise<void> | void;
  onStartVerification: (job: JobInfo) => void;
  onSubmitVerificationXML: (job: JobInfo, xml: string) => Promise<void> | void;
  verificationSubmitting: boolean;
  verificationSubmitError: string | null;
}) {
  const [verificationXML, setVerificationXML] = React.useState("");
  const [syncFeedQuery, setSyncFeedQuery] = React.useState("");
  const [selectedSyncFeedURLs, setSelectedSyncFeedURLs] = React.useState<string[]>([]);
  const [llmUsage, setLLMUsage] = React.useState<LLMUsageRecord[]>([]);
  const [llmUsageError, setLLMUsageError] = React.useState<string | null>(null);
  const [stoppingSync, setStoppingSync] = React.useState(false);
  const [reclassifyScope, setReclassifyScope] = React.useState<ReclassifyScope>("today");
  const [reclassifyLimit, setReclassifyLimit] = React.useState("0");
  const [reclassifyOptions, setReclassifyOptions] = React.useState<ReclassifyOptions | null>(null);
  const [reclassifyOptionsError, setReclassifyOptionsError] = React.useState<string | null>(null);
  const [reclassifying, setReclassifying] = React.useState(false);
  const [stoppingReclassify, setStoppingReclassify] = React.useState(false);
  const [stoppingCleanup, setStoppingCleanup] = React.useState(false);
  const latestJob = jobs[0] ?? null;
  const activeSyncJob = jobs.find((job) => job.job_type === "sync" && ["queued", "running", "waiting_for_user"].includes(job.status)) ?? null;
  const activeBackupJob = jobs.find((job) => job.job_type === "backup" && ["queued", "running"].includes(job.status)) ?? null;
  const activeReclassifyJob = jobs.find((job) => job.job_type === "reclassify" && ["queued", "running"].includes(job.status)) ?? null;
  const activeCleanupJob = jobs.find((job) => (job.job_type === "cleanup" || job.job_type === "cleanup-review") && ["queued", "running"].includes(job.status)) ?? null;
  const cleanupRefreshKey = `${latestJob?.id ?? ""}:${latestJob?.status ?? ""}:${latestJob?.finished_at ?? ""}|${jobs
    .filter((job) => job.job_type === "cleanup" || job.job_type === "cleanup-review")
    .map((job) => `${job.id}:${job.status}:${job.finished_at ?? ""}:${job.progress_current ?? ""}:${job.progress_percent ?? ""}`)
    .join("|")}`;
  const verificationJob = jobs.find((job) => job.status === "waiting_for_user" && job.verification_required) ?? null;
  const savedSyncFeedURLs = React.useMemo(() => feeds.map((feed) => syncFeedIdentity(feed)).filter(Boolean), [feeds]);
  const syncFeedMatches = React.useMemo(() => {
    const query = syncFeedQuery.trim().toLowerCase();
    return feeds.filter((feed) => syncFeedIdentity(feed) && (!query || `${feed.journal} ${feed.url}`.toLowerCase().includes(query)));
  }, [feeds, syncFeedQuery]);

  React.useEffect(() => setVerificationXML(""), [verificationJob?.id]);
  React.useEffect(() => {
    let cancelled = false;
    const since = new Date(Date.now() - 3 * 24 * 60 * 60 * 1000).toISOString();
    void fetchLLMUsage(since).then((items) => {
      if (!cancelled) { setLLMUsage(items); setLLMUsageError(null); }
    }).catch(() => {
      if (!cancelled) setLLMUsageError("Could not load LLM usage.");
    });
    return () => { cancelled = true; };
  }, [latestJob?.finished_at]);
  React.useEffect(() => {
    let cancelled = false;
    void fetchReclassifyOptions().then((options) => {
      if (cancelled) return;
      setReclassifyOptions(options);
      setReclassifyOptionsError(null);
      setReclassifyLimit((current) => String(Math.min(Number.parseInt(current, 10) || 0, options.paper_count)));
    }).catch(() => {
      if (!cancelled) setReclassifyOptionsError("Could not load the database paper count.");
    });
    return () => { cancelled = true; };
  }, [latestJob?.finished_at]);
  React.useEffect(() => {
    const savedURLs = new Set(savedSyncFeedURLs);
    setSelectedSyncFeedURLs((current) => current.filter((url) => savedURLs.has(url)));
  }, [savedSyncFeedURLs]);

  const runSync = () => {
    const selected = selectedSyncFeedURLs.filter((url) => savedSyncFeedURLs.includes(url));
    onRunSync(selected.length > 0 && selected.length < savedSyncFeedURLs.length ? selected : undefined);
  };

  const stopSync = () => {
    if (!activeSyncJob || activeSyncJob.cancel_requested || stoppingSync) return;
    setStoppingSync(true);
    void Promise.resolve(onStopJob(activeSyncJob.id, "sync")).catch(() => undefined).finally(() => setStoppingSync(false));
  };

  const stopReclassify = () => {
    if (!activeReclassifyJob || activeReclassifyJob.cancel_requested || stoppingReclassify) return;
    setStoppingReclassify(true);
    void Promise.resolve(onStopJob(activeReclassifyJob.id, "reclassify")).catch(() => undefined).finally(() => setStoppingReclassify(false));
  };

  const stopCleanup = () => {
    if (!activeCleanupJob || activeCleanupJob.cancel_requested || stoppingCleanup) return;
    setStoppingCleanup(true);
    const jobType = activeCleanupJob.job_type === "cleanup-review" ? "cleanup-review" : "cleanup";
    void Promise.resolve(onStopJob(activeCleanupJob.id, jobType)).catch(() => undefined).finally(() => setStoppingCleanup(false));
  };

  const parsedReclassifyLimit = Number.parseInt(reclassifyLimit, 10);
  const reclassifyLimitIsInteger = /^\d+$/.test(reclassifyLimit.trim());
  const reclassifyPaperCount = reclassifyOptions?.paper_count ?? null;
  const reclassifyLimitValid = reclassifyScope !== "count" || (
    reclassifyPaperCount !== null
    && reclassifyLimitIsInteger
    && Number.isInteger(parsedReclassifyLimit)
    && parsedReclassifyLimit >= 0
    && parsedReclassifyLimit <= reclassifyPaperCount
  );
  React.useEffect(() => {
    // 指定数量范围需要按最新入库拆分已分类/未分类，随输入防抖刷新。
    if (reclassifyScope !== "count" || !reclassifyLimitValid) return;
    const timer = window.setTimeout(() => {
      fetchReclassifyOptions(parsedReclassifyLimit).then((options) => {
        setReclassifyOptions(options);
      }).catch(() => undefined);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [reclassifyScope, reclassifyLimitValid, parsedReclassifyLimit]);
  const reclassifyPreview = (() => {
    if (reclassifyScope === "feedback") {
      return "Papers linked to your profile feedback will be reclassified.";
    }
    if (reclassifyScope === "topics") {
      const total = reclassifyOptions?.topics_paper_count ?? 0;
      return `${total} related papers have no topic yet (never processed or unassigned). This job only assigns topics; relevance decisions are kept.`;
    }
    if (reclassifyOptions === null) {
      return null;
    }
    if (reclassifyScope === "today") {
      const total = reclassifyOptions.today_paper_count;
      return `${total} papers entered today: ${reclassifyOptions.today_classified_count} classified, ${reclassifyOptions.today_unclassified_count} unclassified. This job will process all ${total}.`;
    }
    if (reclassifyScope === "all") {
      const total = reclassifyOptions.paper_count;
      return `${total} papers in the database: ${reclassifyOptions.classified_paper_count} classified, ${reclassifyOptions.unclassified_paper_count} unclassified. This job will process all ${total}.`;
    }
    if (reclassifyScope === "unclassified") {
      const total = reclassifyOptions.unclassified_paper_count;
      return `${total} papers have no classification yet. This job will process all ${total}.`;
    }
    const total = reclassifyOptions.count_paper_count;
    return `${total} newest papers selected: ${reclassifyOptions.count_classified_count} classified, ${reclassifyOptions.count_unclassified_count} unclassified. This job will process all ${total}.`;
  })();
  const confirmReclassify = () => {
    if (!reclassifyLimitValid || reclassifying || activeReclassifyJob) return;
    setReclassifying(true);
    const limit = reclassifyScope === "count" ? parsedReclassifyLimit : 0;
    void Promise.resolve(onReclassify(reclassifyScope, limit)).finally(() => setReclassifying(false));
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-(--line) pb-4">
        <h2 className="text-xl font-semibold text-(--ink)">Dashboard</h2>
        {activeSyncJob ? <Chip color="warning" size="sm" variant="soft">Sync · {activeSyncJob.status}</Chip> : activeReclassifyJob ? <Chip color="warning" size="sm" variant="soft">Reclassification · {activeReclassifyJob.status}</Chip> : activeCleanupJob ? <Chip color="warning" size="sm" variant="soft">Cleanup · {activeCleanupJob.status}</Chip> : <Chip color="success" size="sm" variant="soft">Ready</Chip>}
      </div>

      {verificationJob ? <VerificationPanel job={verificationJob} submitting={verificationSubmitting} submitError={verificationSubmitError} xml={verificationXML} onXMLChange={setVerificationXML} onOpenInBrowser={() => onOpenVerificationInBrowser(verificationJob)} onReopen={() => onStartVerification(verificationJob)} onSubmitXML={() => void onSubmitVerificationXML(verificationJob, verificationXML)} /> : null}

      <section className="border-b border-(--line) pb-6">
        <h3 className="text-sm font-semibold text-(--ink)">Sync</h3>
        {!hasFeeds ? <p className="mt-2 text-sm leading-6 text-muted">Add and save at least one RSS feed before running a manual sync.</p> : null}
        <div className="mt-3 flex flex-wrap gap-2">
          <Button isDisabled={!hasFeeds || Boolean(activeSyncJob) || Boolean(activeReclassifyJob) || Boolean(activeCleanupJob || activeBackupJob)} size="sm" onPress={runSync}>{activeSyncJob ? "Sync running" : activeReclassifyJob ? "Reclassification running" : activeCleanupJob ? "Cleanup running" : activeBackupJob ? "Backup running" : "Sync now"}</Button>
          {activeSyncJob ? <Button isDisabled={stoppingSync || Boolean(activeSyncJob.cancel_requested)} size="sm" variant="danger" onPress={stopSync}>{stoppingSync || activeSyncJob.cancel_requested ? "Stopping…" : "Stop sync"}</Button> : null}
        </div>
        {hasFeeds ? (
          <div className="mt-4"><AdminDisclosure title="Target specific feeds">
              <div className="flex flex-wrap items-end gap-2">
                <TextInputField hideLabel className="min-w-60 flex-1" clearable label="Search feeds for targeted sync" placeholder="Search feeds" value={syncFeedQuery} onChange={setSyncFeedQuery} />
                <Button size="sm" variant="outline" onPress={() => setSelectedSyncFeedURLs(savedSyncFeedURLs)}>Select all</Button>
                <Button isDisabled={selectedSyncFeedURLs.length === 0} size="sm" variant="ghost" onPress={() => setSelectedSyncFeedURLs([])}>Clear</Button>
              </div>
              {/* 已选期刊以可移除 chip 常驻显示，与 Custom range 的已选标签同形态；未选择时提示当前同步范围为全部 feed。 */}
              <div className="mt-2 flex flex-wrap items-center gap-2" aria-label="Selected feeds">
                {selectedSyncFeedURLs.length ? selectedSyncFeedURLs.map((url) => {
                  const label = feeds.find((feed) => syncFeedIdentity(feed) === url)?.journal.trim() || url;
                  return <Button key={url} size="sm" variant="secondary" className="h-auto max-w-full whitespace-normal break-words text-left" aria-label={`Remove ${label}`} onPress={() => setSelectedSyncFeedURLs((current) => current.filter((item) => item !== url))}>{label} ×</Button>;
                }) : <p className="text-sm text-muted">All feeds</p>}
                {selectedSyncFeedURLs.length ? <Button size="sm" variant="ghost" onPress={() => setSelectedSyncFeedURLs([])}>Clear selection</Button> : null}
              </div>
              <div className="mt-2 max-h-52 space-y-0.5 overflow-y-auto pr-1">
                {syncFeedMatches.length === 0 ? <p className="rounded-md border border-(--line) px-3 py-3 text-sm text-muted">No feed matches.</p> : syncFeedMatches.map((feed) => {
                  const url = syncFeedIdentity(feed);
                  return <CheckboxRow key={feed.client_id ?? url} checked={selectedSyncFeedURLs.includes(url)} className="rounded-md px-2 py-1 text-sm" onChange={() => setSelectedSyncFeedURLs((current) => current.includes(url) ? current.filter((item) => item !== url) : [...current, url])}><span className="font-medium text-(--ink)">{feed.journal}</span></CheckboxRow>;
                })}
              </div>
          </AdminDisclosure></div>
        ) : null}
        <div className="mt-4"><AdminDisclosure title="Reclassify papers">
          <div className="space-y-3">
            <SelectField label="Range" value={reclassifyScope} onChange={(value) => setReclassifyScope(value as ReclassifyScope)} options={[
              {value: "today", label: "Today"}, {value: "feedback", label: "Feedback papers"},
              {value: "all", label: "All papers"}, {value: "count", label: "Specific count"},
              {value: "topics", label: "Topic backfill"}, {value: "custom", label: "Custom range"},
            ]}/>
            {reclassifyScope === "custom" ? <CustomReclassifyForm
              busy={Boolean(activeSyncJob || activeReclassifyJob || activeCleanupJob || activeBackupJob)}
              onRun={(request) => onReclassify("custom", 0, request)}
              stopButton={activeReclassifyJob ? <Button size="sm" variant="danger" isDisabled={stoppingReclassify || Boolean(activeReclassifyJob.cancel_requested)} onPress={stopReclassify}>{stoppingReclassify || activeReclassifyJob.cancel_requested ? "Stopping…" : "Stop reclassification"}</Button> : null}
            /> : <>
            {reclassifyScope === "count" ? (
              <TextInputField
                className="max-w-72"
                description={reclassifyPaperCount === null ? "Loading database paper count…" : `Enter 0–${reclassifyPaperCount}. Newest papers are selected first.`}
                disabled={reclassifyPaperCount === null}
                inputMode="numeric"
                label="Number of papers"
                type="number"
                value={reclassifyLimit}
                onChange={setReclassifyLimit}
              />
            ) : null}
            {reclassifyOptionsError ? <p className="text-sm text-rose-700">{reclassifyOptionsError}</p> : null}
            {!reclassifyLimitValid ? <p className="text-sm text-rose-700">Enter a whole number from 0 to {reclassifyPaperCount ?? 0}.</p> : null}
            {reclassifyPreview ? <p className="text-sm leading-6 text-muted">{reclassifyPreview}</p> : null}
            <div className="flex flex-wrap gap-2">
              <Button isDisabled={!reclassifyLimitValid || reclassifying || Boolean(activeReclassifyJob) || Boolean(activeSyncJob) || Boolean(activeCleanupJob || activeBackupJob)} size="sm" onPress={confirmReclassify}>
                {reclassifying || activeReclassifyJob ? "Reclassifying…" : activeSyncJob ? "Sync running" : activeCleanupJob ? "Cleanup running" : activeBackupJob ? "Backup running" : "Confirm reclassification"}
              </Button>
              {activeReclassifyJob ? (
                <Button isDisabled={stoppingReclassify || Boolean(activeReclassifyJob.cancel_requested)} size="sm" variant="danger" onPress={stopReclassify}>
                  {stoppingReclassify || activeReclassifyJob.cancel_requested ? "Stopping…" : "Stop reclassification"}
                </Button>
              ) : null}
            </div>
            </>}
          </div>
        </AdminDisclosure></div>
      </section>

      <section className="border-b border-(--line) pb-6">
        <h3 className="text-sm font-semibold text-(--ink)">Latest activity</h3>
        {latestJob ? <LatestJobPanel feeds={feeds} job={latestJob} /> : <p className="mt-3 text-sm text-muted">No tracked jobs yet.</p>}
      </section>

      <AdminDisclosure title="Cost and usage · last 3 days">
          {llmUsageError ? <p className="text-sm text-rose-700">{llmUsageError}</p> : llmUsage.length === 0 ? <p className="text-sm text-muted">No completed LLM jobs in this window.</p> : (
            <div className="overflow-x-auto"><table className="w-full min-w-[45rem] text-left text-xs"><thead className="border-b border-(--line) text-muted"><tr><th className="py-2 pr-3 font-medium">Time</th><th className="py-2 pr-3 font-medium">Job</th><th className="py-2 pr-3 font-medium">Model</th><th className="py-2 pr-3 font-medium">Requests</th><th className="py-2 pr-3 font-medium">Tokens · hit / miss / output</th><th className="py-2 font-medium">Cost</th></tr></thead><tbody>{llmUsage.map((item) => <tr key={item.job_id} className="border-b border-(--line)/70 last:border-0"><td className="py-2 pr-3 whitespace-nowrap text-muted">{formatJobTime(item.completed_at)}</td><td className="py-2 pr-3 text-(--ink)">{item.job_type} · {item.status}</td><td className="py-2 pr-3 text-muted">{item.model || "Unknown"}</td><td className="py-2 pr-3 text-muted">{formatTokenCount(item.request_count)}</td><td className="py-2 pr-3 whitespace-nowrap text-muted">{formatTokenCount(item.prompt_cache_hit_tokens)} / {formatTokenCount(item.prompt_cache_miss_tokens)} / {formatTokenCount(item.completion_tokens)}</td><td className="py-2 whitespace-nowrap text-(--ink)">{usageCostLabel(item)}</td></tr>)}</tbody></table></div>
          )}
      </AdminDisclosure>

      <UnclassifiedCleanupPanel
        activeJob={activeCleanupJob}
        pipelineBusy={Boolean(activeSyncJob) || Boolean(activeReclassifyJob) || Boolean(activeCleanupJob || activeBackupJob)}
        onCleanup={onCleanup}
        onCleanupReview={onCleanupReview}
        refreshKey={cleanupRefreshKey}
        stopButton={activeCleanupJob ? (
          <Button isDisabled={stoppingCleanup || Boolean(activeCleanupJob.cancel_requested)} size="sm" variant="danger" onPress={stopCleanup}>
            {stoppingCleanup || activeCleanupJob.cancel_requested ? "Stopping…" : "Stop cleanup"}
          </Button>
        ) : null}
      />
    </div>
  );
}
