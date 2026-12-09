import { fetchJSON } from "./fetchJson";

export type DelegatedTask = {
  id: string;
  status: string;
  role: string;
  agent?: string;
  model?: string;
  created_at: string;
  latest_attempt_started_at?: string;
  plan?: string;
  phase?: string;
  workspace?: string;
  deadline?: string;
  pending_permissions?: string[];
  pending_permission_count?: number;
  trace_artifacts?: string[];
  recent_activity?: { id: number; at: string; type: string }[];
  result_ready: boolean;
  next_action: string;
  verification?: {
    status: string;
    candidate_digest: string;
    checks?: { name: string; status: string; exit_code?: number; duration?: number }[];
  };
};

export type DelegationInboxItem = {
  task_id: string;
  status: string;
  revision: number;
  updated_at: string;
  kinds: string[];
  pending_request_ids?: string[];
  next_action: string;
};

export type DelegatedTasksSnapshot = {
  tasks: DelegatedTask[];
  inbox: DelegationInboxItem[];
  omitted?: number;
};

export type DelegatedTaskMessage = {
  sequence: number;
  created_at: string;
  request_id?: string;
  from: string;
  to: string;
  text: string;
  artifact?: string;
  status?: "queued" | "delivered" | "failed";
  session_id?: string;
  session_identity?: string;
  error?: string;
};

/** A linked task without a phase owns the entire plan. */
export function planScopeLabel(phase?: string): string {
  return phase?.trim() || "Entire plan";
}

export async function fetchDelegatedTasks(): Promise<DelegatedTasksSnapshot> {
  return fetchJSON<DelegatedTasksSnapshot>("/api/delegation/tasks");
}

export async function fetchDelegatedTaskMessages(taskID: string): Promise<DelegatedTaskMessage[]> {
  const query = new URLSearchParams({ task_id: taskID });
  return fetchJSON<DelegatedTaskMessage[]>(`/api/delegation/messages?${query.toString()}`);
}

export async function sendDelegatedTaskMessage(
  taskID: string,
  to: string,
  requestID: string,
  text: string,
): Promise<DelegatedTaskMessage> {
  const query = new URLSearchParams({ task_id: taskID });
  return fetchJSON<DelegatedTaskMessage>(`/api/delegation/messages?${query.toString()}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ request_id: requestID, to, text }),
  });
}
