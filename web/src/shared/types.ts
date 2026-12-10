export type Relevance = "direct" | "indirect" | "unrelated";
export type FeedbackState = "open" | "used";
export type ProfileProposalState = "pending" | "applied" | "rejected";
export type ZoteroSaveState = "pending" | "saved" | "error";
export type FeedSubscription = {
  client_id?: string;
  journal: string;
  url: string;
  /** Private rows never expose their feed URL; it resolves from app settings. */
  private?: boolean;
  email_source?: string;
};

export type SettingsConfigSource =
  | "dotenv"
  | "environment"
  | "default"
  | "unset"
  | "settings"
  | "secret_store";

export type SettingOption = {
  value: string;
  label: string;
};

export type SettingsConfigField = {
  key: string;
  label: string;
  description: string;
  section: string;
  input_type: "text" | "password" | "url" | "number" | "decimal" | "select";
  secret: boolean;
  configured: boolean;
  source: SettingsConfigSource;
  stored_in_dotenv: boolean;
  storage_label?: string | null;
  value?: string | null;
  default_value?: string | null;
  options: SettingOption[];
};

export type ClassifierModelView = {
  id: string;
  provider: string;
  label: string;
  base_url: string;
  thinking: "disabled" | "enabled" | string;
  reasoning_effort?: string;
  enabled: boolean;
  default: boolean;
  configured: boolean;
  key_optional: boolean;
  source: SettingsConfigSource | string;
  stored_locally: boolean;
  environment_override: boolean;
};

export type ClassifierModelsResponse = {
  models: ClassifierModelView[];
  enabled_model_ids: string[];
  default_model_id: string;
};

export type ClassifierModelsUpdate = {
  enabled_model_ids: string[];
  default_model_id: string;
  credentials: Record<string, SettingsConfigUpdate>;
  reuse_deepseek_key_for_profile?: boolean;
};

export type ProfileModelView = {
  id: string;
  provider: string;
  label: string;
  base_url: string;
  default: boolean;
  configured: boolean;
  source: SettingsConfigSource | string;
  stored_locally: boolean;
  environment_override: boolean;
};

export type ProfileModelsResponse = {
  models: ProfileModelView[];
  default_model_id: string;
};

export type SettingsConfigResponse = {
  fields: SettingsConfigField[];
  classifier_models: ClassifierModelsResponse;
  profile_models: ProfileModelsResponse;
};

export type AppMeta = {
  name: string;
  version: string;
  mode: string;
  install_dir: string;
  config_dir?: string;
  data_dir: string;
  logs_dir: string;
  static_dir: string;
  tray_settings_path?: string | null;
  server_url?: string | null;
  scheduler_task_name: string;
  process_running: boolean;
};

export type AppHealth = {
  status: string;
  name: string;
  version: string;
  mode: string;
  server_url?: string | null;
};

export type AppUpdate = {
  status: string;
  current_version: string;
  latest_version?: string | null;
  has_update: boolean;
  download_url?: string | null;
  release_notes_url?: string | null;
  detail?: string | null;
  checked_at: string;
};

export type AppControlTarget =
  | "data_dir"
  | "logs_dir"
  | "install_dir"
  | "server_url"
  | "download_url"
  | "release_notes_url";

export type AppControlResponse = {
  ok: boolean;
  action: string;
  target?: string | null;
  detail?: string | null;
};

export type SchedulerSettings = {
  installed: boolean;
  task_name: string;
  mode: string;
  scheduler_backend?: string | null;
  platform?: string | null;
  automatic_supported?: boolean;
  advisory?: string | null;
  scheduled_time?: string | null;
  settings_path?: string | null;
  state?: string | null;
  next_run_time?: string | null;
  last_run_time?: string | null;
  last_result?: number | null;
  command?: string | null;
};

export type AbstractImage = {
  src: string;
  alt?: string | null;
};

export type PaperReadStatus = {
  paper_id: number;
  read_at: string | null;
};

export type Classification = {
  relevance: Relevance;
  confidence: number;
  topic_tags: string[];
  reason: string;
  recommended_action: string;
  model: string;
  translated_title_zh?: string | null;
};

export type FeedbackStatus = {
  has_feedback: boolean;
  corrected_relevance?: Relevance | null;
  // 最近一条 open feedback 的主题纠正：真实主题 id 或哨兵 none（显式无主题）。
  corrected_topic?: string | null;
  note?: string | null;
  latest_feedback_at?: string | null;
  state?: FeedbackState | null;
  used_in_profile?: boolean;
};

export type ZoteroStatus = {
  state?: ZoteroSaveState | null;
  saved: boolean;
  item_key?: string | null;
  last_error?: string | null;
  attempted_at?: string | null;
  saved_at?: string | null;
};

export type ZoteroCollectionOption = {
  key: string;
  name: string;
  path_label: string;
  depth: number;
  parent_key?: string | null;
  is_default: boolean;
};

export type ZoteroCollectionsResponse = {
  collections: ZoteroCollectionOption[];
  default_collection_key?: string | null;
};

export type Paper = {
  journal_key?: string;
  journal_display?: string;
  id: number;
  title: string;
  url: string;
  doi?: string | null;
  journal?: string | null;
  feed_title?: string | null;
  authors?: string[];
  abstract?: string | null;
  abstract_html?: string | null;
  abstract_images: AbstractImage[];
  published_date?: string | null;
  seen_date: string;
  read_at?: string | null;
  classification: Classification;
  feedback_status?: FeedbackStatus | null;
  zotero_status?: ZoteroStatus | null;
};

export type ReportTopic = {
  id: string;
  label: string;
};

export type ReportTopics = {
  items: ReportTopic[];
  counts: Record<string, number>;
  unassigned: number;
  unprocessed: number;
};

export type Report = {
  generated_at: string;
  last_updated_at?: string | null;
  report_date: string;
  totals: Record<string, number>;
  topics?: ReportTopics | null;
  papers: Paper[];
  errors: string[];
  home?: {library_has_papers: boolean; page_size: number};
};

export type FeedbackRecord = {
  id: number;
  paper_id: number;
  paper_title: string;
  paper_url: string;
  original_relevance: Relevance;
  corrected_relevance: Relevance;
  original_topic?: string | null;
  corrected_topic?: string | null;
  note?: string | null;
  state: FeedbackState;
  used_in_profile: boolean;
  created_at: string;
};

export type ProfileMeta = {
  name: string;
  version: number;
  created_at: string;
  updated_at: string;
  source_description: string;
};

export type TopicDefinition = {
  id: string;
  label: string;
};

// 主题哨兵：判定过但无主题。空 tags 数组表示从未判定（存量或 unrelated）。
export const TOPIC_NONE = "none";

export type ProfileFewShot = {
  title: string;
  relevance: Relevance;
  tags: string[];
  rationale: string;
};

// 规则是带可选主题 id 标签的结构化对象；后端兼容旧版纯字符串规则。
export type ProfileRule = {
  text: string;
  topics: string[];
};

export type RelevanceRules = {
  direct: ProfileRule[];
  indirect: ProfileRule[];
  unrelated: ProfileRule[];
};

export type ClassificationProfile = {
  meta: ProfileMeta;
  scope: string;
  relevance_rules: RelevanceRules;
  topic_taxonomy: TopicDefinition[];
  few_shots: ProfileFewShot[];
};

export type ProfileProposalDelta = {
  summary: string;
  direct_rule_additions: string[];
  indirect_rule_additions: string[];
  unrelated_rule_additions: string[];
  scope_rewrite?: string | null;
  tag_additions: TopicDefinition[];
  tag_removals: string[];
};

export type ProposalChangeSection =
  | "scope"
  | "direct_rule"
  | "indirect_rule"
  | "unrelated_rule"
  | "topic";

export type ProposalChangeOperation = "add" | "remove" | "rewrite" | "merge";
export type ProposalChangeStatus = "proposed" | "accepted" | "rejected" | "ignored";

export type ProposalChange = {
  id: string;
  section: ProposalChangeSection;
  operation: ProposalChangeOperation;
  summary: string;
  text_before: string[];
  text_after: string[];
  /** 规则变更携带的主题 label 列表（direct/indirect 专属）。 */
  topics_before?: string[];
  /** Omitted/null preserves source tags; [] explicitly clears them. */
  topics_after?: string[] | null;
  topic_before: TopicDefinition[];
  topic_after: TopicDefinition[];
  rationale: string;
  source_feedback_ids: number[];
  source_paper_ids: number[];
  status: ProposalChangeStatus;
};

export type CurrentProfileResponse = {
  profile: ClassificationProfile | null;
};

export type ProfileProposal = {
  id: number;
  summary: string;
  base_profile_version: number;
  proposed_profile: ClassificationProfile;
  applied_profile?: ClassificationProfile | null;
  changes: ProposalChange[];
  rule_delta: ProfileProposalDelta;
  source_feedback_ids: number[];
  model: string;
  state: ProfileProposalState;
  created_at: string;
  applied_at?: string | null;
  rejected_at?: string | null;
  applied_version?: number | null;
};

export type JobInfo = {
  id: string;
  job_type: string;
  status: string;
  cancel_requested?: boolean;
  message_key?: string | null;
  message?: string | null;
  error?: string | null;
  progress_stage?: string | null;
  progress_current?: number | null;
  progress_total?: number | null;
  progress_percent?: number | null;
  progress_label?: string | null;
  progress_mode?: "item" | "step" | null;
  verification_required?: boolean;
  verification_target?: string | null;
  verification_feed_url?: string | null;
  verification_journal?: string | null;
  verification_host?: string | null;
  verification_method?: "native_webview2" | "browser_manual" | null;
  verification_session_state?: "verified" | "needs_reverify" | null;
  verification_connection_error?: string | null;
  log_path?: string | null;
  warning_count?: number;
  result?: Record<string, unknown> | null;
  created_at: string;
  started_at?: string | null;
  finished_at?: string | null;
  llm_usage?: LLMUsageSummary | null;
};

export type CleanupPaperSummary = {
  id: number;
  title: string;
  url: string;
  doi?: string | null;
  journal?: string | null;
  published_date?: string | null;
  first_seen_at: string;
  classified: boolean;
};

export type CleanupReview = {
  id: number;
  candidate: CleanupPaperSummary;
  matched?: CleanupPaperSummary | null;
  match_type: "title_duplicate" | "doi_conflict" | "doi_uncertain" | string;
  reason: string;
  suggested_action: "keep" | "delete" | "delete_match" | "clear_doi" | "clear_match_doi" | string;
  state: "pending" | "kept" | "deleted" | "doi_cleared" | string;
  decision?: "keep" | "delete" | "delete_match" | "clear_doi" | "clear_match_doi" | string | null;
  created_at: string;
  decided_at?: string | null;
};

export type CleanupStatus = {
  unclassified_paper_count: number;
  pending_review_count: number;
};

// 重分类后的 feedback 纠正对账：主题字段是后端解析好的展示 label。
export type CorrectionStatus = {
  feedback_id: number;
  paper_id: number;
  paper_title: string;
  paper_url: string;
  original_relevance: string;
  corrected_relevance: string;
  current_relevance: string;
  original_topic?: string | null;
  corrected_topic?: string | null;
  current_topic: string;
};

export type ReclassifyReconciliation = {
  checked: number;
  fulfilled: number;
  unfulfilled: CorrectionStatus[];
};

export type LLMPricingBreakdown = {
  model: string;
  snapshot: string;
  tier: "off_peak" | "peak";
  cache_hit_nano_cny_per_token: number;
  cache_miss_nano_cny_per_token: number;
  completion_nano_cny_per_token: number;
};

export type LLMUsageSummary = {
  request_count: number;
  prompt_tokens: number;
  prompt_cache_hit_tokens: number;
  prompt_cache_miss_tokens: number;
  completion_tokens: number;
  models: string[];
  operations: string[];
  pricing_status: "estimated" | "unavailable";
  pricing: LLMPricingBreakdown[];
  estimated_cost_nano_cny?: number | null;
  estimated_cost_cny?: string | null;
};

export type LLMUsageRecord = Omit<LLMUsageSummary, "models" | "operations"> & {
  job_id: string;
  job_type: string;
  status: string;
  model: string;
  completed_at: string;
};

export type SettingsConfigUpdate = {
  value?: string | null;
  clear?: boolean;
};

export const EMPTY_REPORT: Report = {
  generated_at: new Date().toISOString(),
  last_updated_at: null,
  report_date: new Date().toISOString().slice(0, 10),
  totals: {total: 0, direct: 0, indirect: 0, unrelated: 0},
  topics: {items: [], counts: {}, unassigned: 0, unprocessed: 0},
  papers: [],
  errors: [],
};
