import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import {
  coordinatorRequestId,
  fetchCoordinatorState,
  retryCoordinatorEvent,
  sendCoordinatorDecision,
  sendCoordinatorMessage,
  type CoordinatorMessage,
} from "../lib/coordinator";

const statusText: Record<string, string> = {
  accepted: "Accepted",
  pending: "Accepted",
  processing: "Working",
  claimed: "Working",
  retrying: "Retrying",
  completed: "Completed",
  acknowledged: "Completed",
  failed: "Failed",
};

export function CoordinatorConversation() {
  const [messages, setMessages] = useState<CoordinatorMessage[]>([]);
  const [brokerStatus, setBrokerStatus] = useState<"running" | "stopped" | "unknown">("unknown");
  const [loading, setLoading] = useState(true);
  const [sending, setSending] = useState(false);
  const [retryPending, setRetryPending] = useState(false);
  const [draft, setDraft] = useState("");
  const [error, setError] = useState("");
  const [requestId, setRequestId] = useState("");
  const generation = useRef(0);

  const apply = (state: Awaited<ReturnType<typeof fetchCoordinatorState>>) => {
    setMessages(state.messages ?? []);
    setBrokerStatus(state.broker?.status ?? "unknown");
    setLoading(false);
  };

  const refresh = async () => {
    const request = ++generation.current;
    try {
      const state = await fetchCoordinatorState();
      if (request === generation.current) {
        apply(state);
        setError("");
      }
    } catch (reason) {
      if (request === generation.current) setError((reason as Error).message);
    } finally {
      if (request === generation.current) setLoading(false);
    }
  };

  useEffect(() => {
    // Load the durable transcript from the viewer, then keep it current while this panel is open.
    // oxlint-disable-next-line react-hooks/set-state-in-effect
    void refresh();
    const timer = window.setInterval(() => void refresh(), 3000);
    return () => window.clearInterval(timer);
  }, []);

  const send = async (event: FormEvent) => {
    event.preventDefault();
    const text = draft.trim();
    if (!text || sending) return;
    const stableRequestId = requestId || coordinatorRequestId("message");
    setRequestId(stableRequestId);
    setSending(true);
    setError("");
    try {
      const state = await sendCoordinatorMessage(stableRequestId, text);
      generation.current++;
      apply(state);
      setDraft("");
      setRequestId("");
      setRetryPending(false);
    } catch (reason) {
      setError((reason as Error).message);
      setRetryPending(true);
      // Retain both the user's text and its ID when the acceptance response is ambiguous.
    } finally {
      setSending(false);
    }
  };

  const retry = async (message: CoordinatorMessage) => {
    if (sending) return;
    setSending(true);
    setError("");
    try {
      const state = await retryCoordinatorEvent(message.id);
      generation.current++;
      apply(state);
    } catch (reason) {
      setError((reason as Error).message);
    } finally {
      setSending(false);
    }
  };

  const decide = async (message: CoordinatorMessage, decision: "approve" | "reject") => {
    if (
      !message.reply_id ||
      (!message.revision && !message.snapshot_revision) ||
      !message.target_work_id ||
      !message.target_role ||
      sending
    )
      return;
    setSending(true);
    setError("");
    try {
      const state = await sendCoordinatorDecision(
        coordinatorRequestId("decision"),
        message.reply_id,
        message.revision ?? 0,
        decision,
        message.snapshot_revision,
      );
      generation.current++;
      apply(state);
    } catch (reason) {
      setError((reason as Error).message);
      void refresh();
    } finally {
      setSending(false);
    }
  };

  return (
    <section className="coordinator-chat" aria-label="Project conversation">
      {!loading && brokerStatus !== "running" && (
        <p className="agent-panel__note" role="status">
          {brokerStatus === "stopped"
            ? "The coordinator service is stopped. Your message will remain queued until it resumes."
            : "Coordinator service status is unknown. Messages are stored and will resume when the viewer can process them."}
        </p>
      )}
      <ol
        className="coordinator-chat__messages"
        aria-label="Project conversation"
        aria-live="polite"
        aria-relevant="additions text"
      >
        {loading ? (
          <li className="agent-panel__note">Loading project conversation…</li>
        ) : messages.length === 0 ? (
          <li className="agent-panel__empty">
            <p>Ask about project tasks or request work from the active plan.</p>
            <p className="agent-panel__note">
              Answers use the viewer’s current task snapshot. Delegation stays within the active
              plan and declared roles.
            </p>
          </li>
        ) : (
          messages.map((message) => (
            <li
              className={`agent-panel__message agent-panel__message--${message.role}`}
              key={message.id}
            >
              {message.role === "assistant" && message.kind === "task_report" && (
                <span className="coordinator-chat__kind">Task update</span>
              )}
              {message.role === "assistant" && message.kind === "coordinator_notification" && (
                <span className="coordinator-chat__kind">Agent follow-up</span>
              )}
              {message.role === "assistant" &&
                message.kind === "task_report" &&
                message.work_id && (
                  <a
                    className="coordinator-chat__kind"
                    href={`/agent/delegation?task_id=${encodeURIComponent(message.work_id)}`}
                  >
                    Open task {message.work_id}
                  </a>
                )}
              {message.role === "assistant" &&
                message.task_ids?.map((taskId) => (
                  <a
                    className="coordinator-chat__kind"
                    href={`/agent/delegation?task_id=${encodeURIComponent(taskId)}`}
                    key={taskId}
                  >
                    Open delegated task {taskId}
                  </a>
                ))}
              {message.role === "user" && message.status && (
                <span className="coordinator-chat__kind" role="status">
                  {statusText[message.status] ?? message.status}
                </span>
              )}
              {message.skipped_count ? (
                <span className="coordinator-chat__kind" role="status">
                  Coalesced {message.skipped_count} missed scheduled occurrence
                  {message.skipped_count === 1 ? "" : "s"}.
                </span>
              ) : null}
              <p className="agent-panel__part">{message.text}</p>
              {message.error && (
                <p className="agent-panel__note agent-panel__note--error">{message.error}</p>
              )}
              {message.role === "user" && message.status === "failed" && (
                <button
                  type="button"
                  className="agent-panel__action agent-panel__action--secondary"
                  disabled={sending}
                  onClick={() => void retry(message)}
                >
                  Retry this message
                </button>
              )}
              {message.requires_decision && (
                <div className="coordinator-chat__decision">
                  <p className="agent-panel__note">
                    {message.snapshot_revision
                      ? `Approve ${message.target_work_id} as ${message.target_role} from ${message.target_brief ?? "the approved plan item"}. The plan snapshot is rechecked before dispatch.`
                      : `Approve ${message.target_work_id} as ${message.target_role} · source task ${message.work_id} revision ${message.revision}`}
                  </p>
                  {message.target_brief && (
                    <p className="agent-panel__part">{message.target_brief}</p>
                  )}
                  <div className="agent-panel__card-actions">
                    <button
                      type="button"
                      className="agent-panel__action"
                      disabled={sending}
                      onClick={() => void decide(message, "approve")}
                    >
                      Approve {message.target_work_id}
                    </button>
                    <button
                      type="button"
                      className="agent-panel__action agent-panel__action--secondary"
                      disabled={sending}
                      onClick={() => void decide(message, "reject")}
                    >
                      Reject {message.target_work_id}
                    </button>
                  </div>
                </div>
              )}
            </li>
          ))
        )}
      </ol>
      {error && (
        <p className="agent-panel__note agent-panel__note--error" role="alert">
          {error}
        </p>
      )}
      <form className="coordinator-chat__composer" onSubmit={(event) => void send(event)}>
        <label className="coordinator-chat__label" htmlFor="coordinator-message">
          Message the project coordinator
        </label>
        <textarea
          id="coordinator-message"
          value={draft}
          onChange={(event) => setDraft(event.currentTarget.value)}
          rows={3}
          disabled={sending || retryPending}
        />
        <div className="coordinator-chat__composer-actions">
          {requestId && <span className="agent-panel__note">Retry uses the same message ID.</span>}
          <button
            type="submit"
            className="agent-panel__action"
            disabled={sending || draft.trim() === ""}
          >
            {sending ? "Sending…" : requestId ? "Retry sending" : "Send message"}
          </button>
        </div>
      </form>
    </section>
  );
}
