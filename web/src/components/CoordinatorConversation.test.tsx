// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CoordinatorConversation } from "./CoordinatorConversation";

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
      "Coordinator service is stopped",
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
});
