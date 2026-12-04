// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CoordinatorConversation } from "./CoordinatorConversation";
import { COORDINATOR_MESSAGE_PATH, COORDINATOR_RETRY_PATH } from "../lib/coordinator";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("CoordinatorConversation broker status", () => {
  it("shows a stopped broker and a queued handoff", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          broker: { status: "stopped" },
          messages: [
            {
              id: "handoff-1",
              role: "assistant",
              kind: "coordinator_handoff",
              status: "queued",
              text: "The handoff is queued; the Coordinator service is stopped.",
              created_at: "2026-12-02T10:00:00Z",
            },
          ],
        }),
      }),
    );

    render(<CoordinatorConversation />);

    expect((await screen.findByRole("status")).textContent).toContain(
      "coordinator service is stopped",
    );
    expect(screen.getByText(/handoff is queued/)).toBeTruthy();
  });

  it("shows an explicit check when broker health is unknown", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({ broker: { status: "unknown" }, messages: [] }),
      }),
    );

    render(<CoordinatorConversation />);

    expect((await screen.findByRole("status")).textContent).toContain(
      "Coordinator service status is unknown",
    );
  });

  it("sends a conversational message and renders accepted status", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === COORDINATOR_MESSAGE_PATH) {
        return {
          ok: true,
          json: async () => ({
            broker: { status: "running" },
            messages: [
              {
                id: "user-event",
                role: "user",
                text: "Which task is running?",
                status: "accepted",
                created_at: "2026-12-04T10:00:00Z",
              },
            ],
          }),
        } as Response;
      }
      return {
        ok: true,
        json: async () => ({ broker: { status: "running" }, messages: [] }),
      } as Response;
    });
    vi.stubGlobal("fetch", fetchMock);
    const user = userEvent.setup();
    render(<CoordinatorConversation />);

    const composer = await screen.findByRole("textbox", {
      name: "Message the project coordinator",
    });
    await user.type(composer, "Which task is running?");
    await user.click(screen.getByRole("button", { name: "Send message" }));

    expect(await screen.findByText("Which task is running?")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toBe("Accepted");
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        COORDINATOR_MESSAGE_PATH,
        expect.objectContaining({ method: "POST" }),
      ),
    );
  });

  it("keeps the send result when an older poll resolves afterward", async () => {
    let resolveInitial!: (response: Response) => void;
    const initialPoll = new Promise<Response>((resolve) => {
      resolveInitial = resolve;
    });
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === COORDINATOR_MESSAGE_PATH) {
        return {
          ok: true,
          json: async () => ({
            broker: { status: "running" },
            messages: [
              {
                id: "fresh-event",
                role: "user",
                text: "Show the current plan status",
                status: "accepted",
                created_at: "2026-12-04T10:00:00Z",
              },
            ],
          }),
        } as Response;
      }
      return initialPoll;
    });
    vi.stubGlobal("fetch", fetchMock);
    const user = userEvent.setup();
    render(<CoordinatorConversation />);

    const composer = screen.getByRole("textbox", {
      name: "Message the project coordinator",
    });
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    await user.type(composer, "Show the current plan status");
    await user.click(screen.getByRole("button", { name: "Send message" }));

    expect(await screen.findByText("Show the current plan status")).toBeTruthy();
    resolveInitial({
      ok: true,
      json: async () => ({ broker: { status: "running" }, messages: [] }),
    } as Response);

    await waitFor(() => expect(screen.getByText("Show the current plan status")).toBeTruthy());
    expect(screen.getByRole("status").textContent).toBe("Accepted");
  });

  it("retries an ambiguous acceptance with the same request ID and text", async () => {
    let posts = 0;
    const bodies: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === COORDINATOR_MESSAGE_PATH) {
          bodies.push(String(init?.body));
          posts++;
          if (posts === 1) throw new Error("connection closed before the response arrived");
          return {
            ok: true,
            json: async () => ({
              broker: { status: "running" },
              messages: [
                {
                  id: "stable-event",
                  role: "user",
                  text: "Show task status",
                  status: "accepted",
                  created_at: "2026-12-04T10:00:00Z",
                },
              ],
            }),
          } as Response;
        }
        return {
          ok: true,
          json: async () => ({ broker: { status: "running" }, messages: [] }),
        } as Response;
      }),
    );
    const user = userEvent.setup();
    render(<CoordinatorConversation />);

    const composer = await screen.findByRole("textbox", {
      name: "Message the project coordinator",
    });
    await user.type(composer, "Show task status");
    await user.click(screen.getByRole("button", { name: "Send message" }));
    expect(await screen.findByRole("button", { name: "Retry sending" })).toBeTruthy();
    expect(composer.hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "Retry sending" }));

    await waitFor(() => expect(bodies).toHaveLength(2));
    expect(bodies[1]).toBe(bodies[0]);
  });

  it("retries a failed turn by its durable event ID", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === COORDINATOR_RETRY_PATH) {
        return {
          ok: true,
          json: async () => ({
            broker: { status: "running" },
            messages: [
              {
                id: "user-event",
                role: "user",
                text: "Please summarize",
                status: "accepted",
                created_at: "2026-12-04T10:00:00Z",
              },
            ],
          }),
        } as Response;
      }
      return {
        ok: true,
        json: async () => ({
          broker: { status: "running" },
          messages: [
            {
              id: "user-event",
              role: "user",
              text: "Please summarize",
              status: "failed",
              error: "Provider timed out",
              created_at: "2026-12-04T10:00:00Z",
            },
          ],
        }),
      } as Response;
    });
    vi.stubGlobal("fetch", fetchMock);
    const user = userEvent.setup();
    render(<CoordinatorConversation />);

    await user.click(await screen.findByRole("button", { name: "Retry this message" }));

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        COORDINATOR_RETRY_PATH,
        expect.objectContaining({
          method: "POST",
          body: JSON.stringify({ event_id: "user-event" }),
        }),
      ),
    );
    expect(screen.getByRole("status").textContent).toBe("Accepted");
  });

  it("submits chat approval against its frozen plan snapshot", async () => {
    let decisionBody = "";
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === "/api/coordinator/decision") {
          decisionBody = String(init?.body);
          return {
            ok: true,
            json: async () => ({ broker: { status: "running" }, messages: [] }),
          } as Response;
        }
        return {
          ok: true,
          json: async () => ({
            broker: { status: "running" },
            messages: [
              {
                id: "approval-1",
                reply_id: "approval-1",
                role: "assistant",
                text: "Run the check?",
                kind: "approval_required",
                created_at: "2026-12-04T10:00:00Z",
                target_work_id: "c1",
                target_role: "backend",
                target_brief: "Run the accepted check",
                snapshot_revision: "plan-snapshot",
                requires_decision: true,
              },
            ],
          }),
        } as Response;
      }),
    );
    const user = userEvent.setup();
    render(<CoordinatorConversation />);

    await user.click(await screen.findByRole("button", { name: "Approve c1" }));

    await waitFor(() => expect(decisionBody).not.toBe(""));
    expect(JSON.parse(decisionBody)).toMatchObject({
      approval_id: "approval-1",
      revision: 0,
      snapshot_revision: "plan-snapshot",
      decision: "approve",
    });
  });
});
