// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { DelegationPage } from "./DelegationPage";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

async function renderDelegationTask(phase?: string, inbox: unknown[] = [], verification?: unknown) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        tasks: [
          {
            id: "task-1",
            status: "running",
            role: "backend",
            created_at: "2026-11-19T10:00:00Z",
            plan: "context/plan/example.md",
            phase,
            result_ready: false,
            next_action: "Wait for the result",
            verification,
          },
        ],
        inbox,
      }),
    }),
  );
  render(
    <MemoryRouter>
      <DelegationPage />
    </MemoryRouter>,
  );
  return screen.findByText("Plan scope");
}

describe("DelegationPage plan scope", () => {
  it("shows an explicit whole-plan scope when no phase is linked", async () => {
    const label = await renderDelegationTask();
    expect(label.parentElement?.querySelector("dd")?.textContent).toContain("Entire plan");
  });

  it("preserves the linked phase scope", async () => {
    const label = await renderDelegationTask("c2");
    expect(label.parentElement?.querySelector("dd")?.textContent).toContain("c2");
  });

  it("shows declared check failures and keeps acceptance under principal review", async () => {
    await renderDelegationTask(undefined, [], {
      status: "failed",
      candidate_digest: "digest",
      checks: [{ name: "unit", status: "failed", exit_code: 1 }],
    });
    expect(screen.getByText("Declared checks · failed")).toBeTruthy();
    expect(screen.getByText("unit · failed · exit 1")).toBeTruthy();
    expect(
      screen.getByText("Review this outcome before accepting or applying the result."),
    ).toBeTruthy();
  });

  it("shows grouped pending decisions and selects the associated task", async () => {
    await renderDelegationTask(undefined, [
      {
        task_id: "task-1",
        status: "intervention_required",
        revision: 4,
        updated_at: "2026-11-19T10:00:00Z",
        kinds: ["intervention", "permission"],
        pending_request_ids: ["request-a", "request-b"],
        next_action: "Review each pending permission and resolve it through the CLI",
      },
    ]);
    expect(screen.getByRole("heading", { name: "Needs your attention" })).toBeTruthy();
    const item = screen.getByRole("button", { name: /2 pending permission requests/ });
    fireEvent.click(item);
    expect(item.getAttribute("aria-pressed")).toBe("true");
    expect(item.textContent).toContain("request-a, request-b");
  });

  it("queues a principal message to the running subagent and shows its delivery state", async () => {
    const sent: { request_id: string; to: string; text: string }[] = [];
    const message = {
      sequence: 1,
      created_at: "2026-11-19T10:01:00Z",
      request_id: "delegation-message-test-id",
      from: "principal",
      to: "copilot",
      text: "Check the failing integration case",
      status: "queued",
    };
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).startsWith("/api/delegation/messages")) {
        if (init?.method === "POST") {
          sent.push(JSON.parse(String(init.body)) as (typeof sent)[number]);
          return { ok: true, json: async () => message } as Response;
        }
        return { ok: true, json: async () => (sent.length ? [message] : []) } as Response;
      }
      return {
        ok: true,
        json: async () => ({
          tasks: [
            {
              id: "task-1",
              status: "running",
              role: "backend",
              agent: "copilot",
              created_at: "2026-11-19T10:00:00Z",
              result_ready: false,
              next_action: "Wait for the result",
            },
          ],
          inbox: [],
        }),
      } as Response;
    });
    vi.stubGlobal("fetch", fetchMock);
    render(
      <MemoryRouter>
        <DelegationPage />
      </MemoryRouter>,
    );

    await screen.findByText("No messages have been exchanged for this task.");
    fireEvent.change(screen.getByLabelText("Message the active subagent"), {
      target: { value: "Check the failing integration case" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send message" }));

    expect(await screen.findByText("queued")).toBeTruthy();
    expect(screen.getByText("Check the failing integration case")).toBeTruthy();
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ to: "copilot", text: "Check the failing integration case" });
    expect(sent[0].request_id).toMatch(/^delegation-message-[A-Za-z0-9_-]+$/);
  });
});
