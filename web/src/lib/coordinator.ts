export const COORDINATOR_STATE_PATH = "/api/coordinator/state";
export const COORDINATOR_MESSAGE_PATH = "/api/coordinator/message";
export const COORDINATOR_DECISION_PATH = "/api/coordinator/decision";
export const COORDINATOR_RETRY_PATH = "/api/coordinator/retry";

export interface CoordinatorMessage {
  id: string;
  role: "user" | "assistant";
  text: string;
  kind?: string;
  status?:
    | "accepted"
    | "processing"
    | "completed"
    | "failed"
    | "retrying"
    | "pending"
    | "claimed"
    | "acknowledged";
  error?: string;
  created_at: string;
  reply_id?: string;
  work_id?: string;
  revision?: number;
  target_work_id?: string;
  target_role?: string;
  target_brief?: string;
  snapshot_revision?: string;
  task_ids?: string[];
  requires_decision?: boolean;
  skipped_count?: number;
}

export interface CoordinatorConversation {
  session_identity?: string;
  messages: CoordinatorMessage[];
  broker: {
    status: "running" | "stopped" | "unknown";
    mode?: "manual" | "supervised";
    started_at?: string;
  };
}

export async function fetchCoordinatorState(): Promise<CoordinatorConversation> {
  const response = await fetch(COORDINATOR_STATE_PATH, { headers: { Accept: "application/json" } });
  return readCoordinatorResponse(response);
}

export async function sendCoordinatorMessage(
  requestId: string,
  text: string,
): Promise<CoordinatorConversation> {
  const response = await fetch(COORDINATOR_MESSAGE_PATH, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ request_id: requestId, text }),
  });
  return readCoordinatorResponse(response);
}

export async function retryCoordinatorEvent(eventId: string): Promise<CoordinatorConversation> {
  const response = await fetch(COORDINATOR_RETRY_PATH, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ event_id: eventId }),
  });
  return readCoordinatorResponse(response);
}

export async function sendCoordinatorDecision(
  requestId: string,
  approvalId: string,
  revision: number,
  decision: "approve" | "reject",
  snapshotRevision?: string,
): Promise<CoordinatorConversation> {
  const response = await fetch(COORDINATOR_DECISION_PATH, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({
      request_id: requestId,
      approval_id: approvalId,
      revision,
      snapshot_revision: snapshotRevision,
      decision,
    }),
  });
  return readCoordinatorResponse(response);
}

async function readCoordinatorResponse(response: Response): Promise<CoordinatorConversation> {
  if (!response.ok) {
    const payload = (await response.json().catch(() => null)) as { error?: string } | null;
    throw new Error(payload?.error ?? `the viewer answered ${response.status}`);
  }
  return (await response.json()) as CoordinatorConversation;
}

export function coordinatorRequestId(prefix: string): string {
  const id =
    globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  return `${prefix}-${id.replace(/[^A-Za-z0-9_-]/g, "")}`;
}
