export interface Status {
  banner: string;
  version: string;
  profile: string;
  generation: number;
  scenario: string;
  sim_time: string;
  real_time: string;
  clock_mode: string;
  queue: Record<string, number>;
  workers: { id: string; heartbeat_age_seconds: number }[];
  known_discrepancies: number;
  contracts_revision: string;
  rule_version: string;
  fault_hits: number;
  external_dial_attempts: number;
}

export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

export interface Person {
  alias: string;
  pid: string;
  cid: string;
  state: number;
  at: string;
  categories: { code: string; valid_from: string; valid_to: string }[];
  enrollments: { contract: string; stencil: string; provider: string }[];
  deceased_on: string;
}

export interface Provider {
  id: string;
  uic: string;
  name: string;
  insurance_house: string;
}

export interface Contract {
  contract: string;
  category: string;
  valid_from: string;
  valid_to: string;
  physicians: { stencil: string; valid_from: string; valid_to: string }[];
}

export interface RequestRow {
  trace_id: string;
  real_time: string;
  sim_time?: string;
  service: string;
  operation: string;
  provider: string;
  http_status: number;
  outcome: string;
  error_class: string;
  schema: string;
  xml_path: string;
  phase: string;
  duration_ms: number;
  rule_ids: string[];
  fault_id: string;
  detail: string;
  layer: string;
  report_id?: string;
}

export interface ReportRow {
  id: string;
  provider: string;
  file_name: string;
  report_type: string;
  contract: string;
  state: string;
  result: string;
  attempts: number;
  cycle: number;
  possible_duplicate: boolean;
  received_sim: string;
  rule_version: string;
  reference_version: number;
  last_error: string;
}

export interface Finding {
  rule_id: string;
  severity: string;
  source: string;
  source_ref: string;
  entity_path: string;
  app_id: string;
  local_code: string;
  message: string;
}

export interface ReportDetail extends Omit<ReportRow, "attempts"> {
  app_id: string;
  attempts_in_cycle: number;
  xml_sha256: string;
  archive_sha256: string;
  due_at: string;
  attempts: { cycle: number; attempt: number; lease_version: number; worker: string; outcome: string; error: string; retry_due_at?: string }[];
  items: { path: string; type: string; app_id: string; state: boolean; findings: Finding[] | null }[];
}

export interface FaultRule {
  id: string;
  priority: number;
  match: { service?: string; operation?: string; provider?: string; file_name?: string };
  phase: string;
  effect: { type: string; status?: number; latency_ms?: number; seconds?: number };
  max_hits: number | null;
  enabled: boolean;
  hits: number;
  created_at?: string;
  disarmed_at?: string;
}

export interface CardView {
  alias: string;
  kind: string;
  state: string;
  person_alias: string;
  wrong_pin_count: number;
}

export interface ReaderView {
  id: string;
  label: string;
  state: string;
  connected: boolean;
  network: string;
  pin_mode: string;
  card_present: boolean;
  card?: CardView;
  insertion_id?: string;
  insertion_generation: number;
  active_sessions: number;
  pending_local_services: number;
  max_wrong_pins: number;
}

export interface ReadersResponse {
  items: ReaderView[];
  cards: CardView[];
  event_types: string[];
  agent_url: string;
  allowed_origins: string[];
}

export interface CompatEntry {
  service: string;
  operation: string;
  variant?: string;
  evidence: string;
  status: string;
  profile: string;
  tests?: string[];
  limitations?: string;
  gaps?: string[];
  milestone: string;
}

export interface Capabilities {
  revision: string;
  profile: string;
  entries: CompatEntry[];
  summary: Record<string, number>;
  discrepancies: { id: string; title: string; decision: string; evidence: string; test: string }[];
}

export interface RuleRow {
  id: string;
  version: number;
  source: string;
  source_ref: string;
  evidence?: string;
  evaluator: string;
  scope: string[];
  severity: string;
  local_code: string;
  message: string;
  enabled: boolean;
  tests?: string[];
  notes?: string;
}
