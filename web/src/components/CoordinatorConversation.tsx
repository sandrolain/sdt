import { useEffect, useState } from "react";
import {
  coordinatorRequestId,
  fetchCoordinatorState,
  sendCoordinatorDecision,
  type CoordinatorMessage,
} from "../lib/coordinator";

export function CoordinatorConversation() {
  const [messages, setMessages] = useState<CoordinatorMessage[]>([]);
  const [brokerStatus, setBrokerStatus] = useState<"running" | "stopped" | "unknown">("unknown");
  const [loading, setLoading] = useState(true);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");

  const refresh = async () => {
    try {
      const state = await fetchCoordinatorState();
      setMessages((state.messages ?? []).filter((message) => message.role === "assistant"));
      setBrokerStatus(state.broker?.status ?? "unknown");
      setError("");
    } catch (reason) {
      setError((reason as Error).message);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    // Load the durable transcript from the viewer, then keep it current while this tab is open.
    // oxlint-disable-next-line react-hooks/set-state-in-effect
    void refresh();
    const timer = window.setInterval(() => void refresh(), 5000);
    return () => window.clearInterval(timer);
  }, []);

  if (!loading && messages.length === 0 && error === "" && brokerStatus === "running") return null;

  const decide = async (message: CoordinatorMessage, decision: "approve" | "reject") => {
    if (
      !message.reply_id ||
      !message.revision ||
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
        message.revision,
        decision,
      );
      setMessages((state.messages ?? []).filter((entry) => entry.role === "assistant"));
      setBrokerStatus(state.broker?.status ?? "unknown");
    } catch (reason) {
      setError((reason as Error).message);
      void refresh();
    } finally {
      setSending(false);
    }
  };

  return (
    <section className="coordinator-chat" aria-label="Coordinator updates">
      {!loading && brokerStatus !== "running" && (
        <p className="agent-panel__note" role="status">
          {brokerStatus === "stopped"
            ? "Coordinator service is stopped. Queued handoffs will wait until you run `sdt agent coordinator broker start`."
            : "Coordinator service status is unknown. Check it with `sdt agent coordinator broker status`."}
        </p>
      )}
      <ol className="coordinator-chat__messages" aria-label="Project updates" aria-live="polite">
        {loading ? (
          <li className="agent-panel__note">Loading project updates…</li>
        ) : messages.length === 0 ? (
          <li className="agent-panel__note">Project updates are unavailable.</li>
        ) : (
          messages.map((message) => (
            <li className="agent-panel__message agent-panel__message--assistant" key={message.id}>
              {message.kind === "task_report" && (
                <span className="coordinator-chat__kind">Task update</span>
              )}
              {message.kind === "coordinator_notification" && (
                <span className="coordinator-chat__kind">Agent follow-up</span>
              )}
              {message.kind === "task_report" && message.work_id && (
                <a
                  className="coordinator-chat__kind"
                  href={`/agent/delegation?task_id=${encodeURIComponent(message.work_id)}`}
                >
                  Open task {message.work_id}
                </a>
              )}
              {message.skipped_count ? (
                <span className="coordinator-chat__kind" role="status">
                  Coalesced {message.skipped_count} missed scheduled occurrence
                  {message.skipped_count === 1 ? "" : "s"}.
                </span>
              ) : null}
              <p className="agent-panel__part">{message.text}</p>
              {message.requires_decision && (
                <div className="coordinator-chat__decision">
                  <p className="agent-panel__note">
                    Approve {message.target_work_id} as {message.target_role} · source task{" "}
                    {message.work_id} revision {message.revision}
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
    </section>
  );
}
