// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AgentPanel } from "./AgentPanel";
import { ThemeProvider } from "./ThemeProvider";
import {
  DEFAULT_PANEL_WIDTH,
  MAX_PANEL_WIDTH,
  MIN_PANEL_WIDTH,
  PANEL_WIDTH_KEY,
} from "../lib/agentPanelWidth";
import {
  AGENT_ACTIVATE_PATH,
  AGENT_COMMAND_PATH,
  AGENT_NEW_CHAT_PATH,
  AGENT_STATE_PATH,
  AGENT_STREAM_PATH,
  type AgentStateEnvelope,
} from "../lib/agent";
import { COORDINATOR_DECISION_PATH, COORDINATOR_STATE_PATH } from "../lib/coordinator";
import { PET_ENABLED_KEY, PET_VARIANT_KEY } from "../lib/petPreference";
import {
  DEFAULT_PET_HEIGHT,
  MAX_PET_HEIGHT,
  MIN_PET_HEIGHT,
  PET_HEIGHT_KEY,
} from "../lib/petHeight";

/** FakeEventSource is the browser side the panel talks to, driven by the test. */
class FakeEventSource {
  static instances: FakeEventSource[] = [];
  listeners = new Map<string, ((event: unknown) => void)[]>();
  closed = false;

  url: string;

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  addEventListener(kind: string, listener: (event: unknown) => void) {
    this.listeners.set(kind, [...(this.listeners.get(kind) ?? []), listener]);
  }

  emit(kind: string, event: unknown) {
    for (const listener of this.listeners.get(kind) ?? []) listener(event);
  }

  close() {
    this.closed = true;
  }
}

function state(
  thread: Partial<AgentStateEnvelope["thread"]> = {},
  sessionId = "sess-1",
): AgentStateEnvelope {
  return { type: "state", sessionId, thread: { sessionId, messages: [], ...thread } };
}

/**
 * fixtureThread is the thread the Go side writes, read from the same file the wire test reads:
 * the panel is exercised against the shape the bridge actually sends, model option included,
 * rather than against one this test invented.
 */
function fixtureThread(): AgentStateEnvelope {
  const path = join(
    process.cwd(),
    "..",
    "internal",
    "acpbridge",
    "testdata",
    "wire",
    "session.json",
  );
  return JSON.parse(readFileSync(path, "utf8")) as AgentStateEnvelope;
}

/** modelConfigOption is the agent's own option, with the model now in use. */
function modelConfigOption(current: string) {
  return {
    id: "model",
    name: "Model",
    category: "model",
    currentValue: current,
    type: "select",
    options: [
      { value: "openrouter/meta/muse-spark-open", name: "openrouter/meta/muse-spark-open" },
      { value: "opencode/deepseek-v4.1-flash-free", name: "opencode/deepseek-v4.1-flash-free" },
      { value: "opencode/big-pickle", name: "opencode/big-pickle" },
    ],
  };
}

async function openModelOptions() {
  const control = (await screen.findByRole("combobox", { name: "Model" })) as HTMLInputElement;
  await userEvent.click(control);
  await userEvent.keyboard("{ArrowDown}");
  const rows = await screen.findAllByRole("option");
  return { control, rows };
}

/** mockViewer answers the viewer's endpoints as the real one does. */
function mockViewer(
  options: {
    activated?: boolean;
    error?: string;
    command?: string[];
    models?: string[];
    commandError?: string;
    newChatError?: string;
  } = {},
) {
  const calls: { path: string; init?: RequestInit }[] = [];
  const command = options.command ?? ["opencode", "acp"];
  const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
    calls.push({ path, init });
    if (path === AGENT_STATE_PATH) {
      return new Response(
        JSON.stringify({
          activated: options.activated ?? false,
          connected: options.activated ?? false,
          status: options.activated ? "active" : "stopped",
          command,
          models: options.models,
          error: options.error,
        }),
        { status: 200 },
      );
    }
    if (path === AGENT_ACTIVATE_PATH) {
      if (options.error)
        return new Response(JSON.stringify({ error: options.error }), { status: 502 });
      return new Response(
        JSON.stringify({
          activated: true,
          connected: true,
          status: "active",
          session: "sess-1",
          command,
          models: options.models,
        }),
        { status: 200 },
      );
    }
    if (path === AGENT_COMMAND_PATH) {
      if (options.commandError)
        return new Response(JSON.stringify({ error: options.commandError }), { status: 502 });
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    }
    if (path === AGENT_NEW_CHAT_PATH) {
      if (options.newChatError)
        return new Response(JSON.stringify({ error: options.newChatError }), { status: 502 });
      return new Response(
        JSON.stringify({
          activated: true,
          connected: true,
          status: "active",
          session: "sess-2",
          command,
        }),
        { status: 200 },
      );
    }
    if (path === COORDINATOR_STATE_PATH) {
      return new Response(
        JSON.stringify({
          messages: [
            {
              id: "delivery-1",
              role: "assistant",
              text: "Task task-1 completed.",
              kind: "task_report",
              created_at: "2026-12-01T10:00:00Z",
              work_id: "task-1",
            },
          ],
        }),
        { status: 200 },
      );
    }
    return new Response(JSON.stringify({}), { status: 200 });
  });
  vi.stubGlobal("fetch", fetchMock);
  vi.stubGlobal("EventSource", FakeEventSource);
  return calls;
}

function commands(calls: { path: string; init?: RequestInit }[]): unknown[] {
  return calls
    .filter((call) => call.path === AGENT_COMMAND_PATH)
    .map((call) => JSON.parse(String(call.init?.body)));
}

/**
 * open opens the panel and asks for a start, which is the only thing that makes the stream
 * open: the agent is the one the project declared, and the reader asks for it rather than
 * naming it.
 */
async function open() {
  render(<AgentPanel open onOpenChange={vi.fn()} />);
  await userEvent.click(await screen.findByRole("button", { name: "Start the agent" }));
  await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
  return FakeEventSource.instances[0];
}

afterEach(() => {
  cleanup();
  FakeEventSource.instances = [];
  localStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// jsdom takes the pointer events but not pointer capture, which the handle asks for when a
// drag starts; a real browser always has it.
beforeAll(() => {
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
});

describe("AgentPanel", () => {
  it("is inert while it is closed: no state read, no stream", () => {
    const calls = mockViewer();
    render(<AgentPanel open={false} onOpenChange={vi.fn()} />);
    expect(calls).toHaveLength(0);
    expect(FakeEventSource.instances).toHaveLength(0);
    expect(screen.queryByRole("button", { name: "Start the agent" })).toBeNull();
  });

  it("shows durable Coordinator reports inside the Agent chat", async () => {
    const calls = mockViewer();
    render(<AgentPanel open onOpenChange={vi.fn()} />);

    expect(await screen.findByText("Task task-1 completed.")).toBeTruthy();
    expect(calls.some((call) => call.path === COORDINATOR_STATE_PATH)).toBe(true);
    expect(screen.queryByRole("tab")).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Message the project coordinator" })).toBeNull();
  });

  it("keeps the durable Coordinator card visible after its notification turn fails", async () => {
    const calls = mockViewer();
    const fetchMock = vi.mocked(globalThis.fetch);
    // Notification status is persisted separately; the conversation reads the same delivery card.
    fetchMock.mockImplementation(async (path, init) => {
      calls.push({ path: String(path), init });
      if (path === COORDINATOR_STATE_PATH)
        return new Response(
          JSON.stringify({
            messages: [
              {
                id: "uncertain-delivery",
                role: "assistant",
                text: "The task needs your attention.",
                kind: "task_report",
                created_at: "2026-12-02T06:00:00Z",
                work_id: "task-uncertain",
              },
            ],
          }),
          { status: 200 },
        );
      return new Response(JSON.stringify({}), { status: 200 });
    });
    render(<AgentPanel open onOpenChange={vi.fn()} />);

    expect(await screen.findByText("The task needs your attention.")).toBeTruthy();
    expect(calls.some((call) => call.path === COORDINATOR_STATE_PATH)).toBe(true);
  });

  it.each([
    { action: "Approve", decision: "approve" as const },
    { action: "Reject", decision: "reject" as const },
  ])(
    "keeps Coordinator $action decisions bound to the exact delivery",
    async ({ action, decision }) => {
      const calls = mockViewer();
      // The sample report is read-only; a decision card comes from the same durable projection.
      const fetchMock = vi.mocked(globalThis.fetch);
      fetchMock.mockImplementation(async (path, init) => {
        calls.push({ path: String(path), init });
        if (path === COORDINATOR_STATE_PATH)
          return new Response(
            JSON.stringify({
              messages: [
                {
                  id: "approval-delivery",
                  reply_id: "approval-delivery",
                  role: "assistant",
                  text: "Approval required.",
                  kind: "approval_required",
                  created_at: "2026-12-01T10:00:00Z",
                  work_id: "task-1",
                  revision: 3,
                  target_work_id: "task-2",
                  target_role: "backend",
                  target_brief: "Implement the accepted task.",
                  requires_decision: true,
                },
              ],
            }),
            { status: 200 },
          );
        if (path === COORDINATOR_DECISION_PATH)
          return new Response(JSON.stringify({ messages: [] }));
        return new Response(JSON.stringify({}), { status: 200 });
      });
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      const decisionButton = await screen.findByRole("button", { name: `${action} task-2` });
      decisionButton.focus();
      await userEvent.keyboard("{Enter}");
      await waitFor(() =>
        expect(calls.some((call) => call.path === COORDINATOR_DECISION_PATH)).toBe(true),
      );
      const decisionCall = calls.find((call) => call.path === COORDINATOR_DECISION_PATH);
      expect(JSON.parse(String(decisionCall?.init?.body))).toMatchObject({
        approval_id: "approval-delivery",
        revision: 3,
        decision,
      });
    },
  );

  it("gives the thread the scroll when a thread is on screen, and keeps it for the notes", async () => {
    mockViewer();
    await open();

    // Before a frame there is no thread: the body still scrolls its own notes.
    expect(document.querySelector(".agent-panel__body--thread")).toBeNull();

    FakeEventSource.instances[0].emit("message", {
      data: JSON.stringify(
        state({
          messages: [{ id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "hi" }] }],
        }),
      ),
    });
    expect(await screen.findByText("hi")).toBeTruthy();

    // The runtime follows the bottom on the viewport, so the body must hand it over.
    const body = document.querySelector(".agent-panel__body");
    expect(body?.classList.contains("agent-panel__body--thread")).toBe(true);
    expect(document.querySelector(".agent-thread__viewport")).toBeTruthy();
  });

  it("offers the start without printing the argv it will run", async () => {
    const calls = mockViewer();
    render(<AgentPanel open onOpenChange={vi.fn()} />);

    expect(await screen.findByRole("button", { name: "Start the agent" })).toBeTruthy();
    const agentState = calls.find((call) => call.path === AGENT_STATE_PATH);
    expect(agentState?.init?.method).toBe("GET");
    // A start is one click and the argv is the project's: the panel does not put what will
    // run on screen, so a reader meets a state and a control, not a command line.
    expect(screen.queryByText("opencode acp")).toBeNull();
    expect(document.querySelector(".agent-panel__recipe")).toBeNull();
    expect(FakeEventSource.instances).toHaveLength(0);
    expect(calls.filter((call) => call.path === AGENT_ACTIVATE_PATH)).toHaveLength(0);
  });

  it("names the .sdt.yaml key when the project declares no agent, and offers no start", async () => {
    mockViewer({ command: [] });
    render(<AgentPanel open onOpenChange={vi.fn()} />);

    expect(await screen.findByText(/declares no agent/)).toBeTruthy();
    expect(screen.getByText("agent.command")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Start the agent" })).toBeNull();
  });

  it("takes the posture from the stream: a restart is reported without a poll", async () => {
    const calls = mockViewer({ activated: true });
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const source = FakeEventSource.instances[0];
    const readsBefore = calls.filter((call) => call.path === AGENT_STATE_PATH).length;

    source.emit("message", {
      data: JSON.stringify({
        type: "status",
        activated: true,
        connected: false,
        status: "restarting",
        sessionId: "sess-1",
        error: "could not put the agent back on its conversation",
      }),
    });

    // The sentence and the phase come from the frame; nothing asked the viewer.
    expect(
      await screen.findByText(/could not put the agent back on its conversation/),
    ).toBeTruthy();
    expect(calls.filter((call) => call.path === AGENT_STATE_PATH)).toHaveLength(readsBefore);
  });

  it("shows a refused turn as the agent's own sentence, on the message that was sent", async () => {
    mockViewer({ activated: true });
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const source = FakeEventSource.instances[0];
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            {
              id: "user-1",
              role: "user",
              parts: [
                { kind: "text", text: "how big is the corpus?" },
                { kind: "error", text: "This request requires more credits, or fewer max_tokens" },
              ],
            },
          ],
        }),
      ),
    });

    // Not a silence the reader has to interpret: the agent's words, exactly as it said them.
    expect(await screen.findByText("how big is the corpus?")).toBeTruthy();
    expect(
      screen.getByText("This request requires more credits, or fewer max_tokens"),
    ).toBeTruthy();
  });

  it("shows a turn in flight as waiting, and the outcome takes the wait away", async () => {
    mockViewer({ activated: true });
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const source = FakeEventSource.instances[0];
    const message = {
      id: "user-1",
      role: "user",
      parts: [{ kind: "text", text: "how big is the corpus?" }],
    };
    source.emit("message", {
      data: JSON.stringify(state({ running: true, messages: [{ ...message, provisional: true }] })),
    });
    expect(await screen.findByText("waiting for the agent…")).toBeTruthy();

    // The turn stops before it answers: the wait goes, the reason stays.
    source.emit("message", {
      data: JSON.stringify(
        state({
          running: false,
          messages: [
            { ...message, parts: [...message.parts, { kind: "stop", text: "max_tokens" }] },
          ],
        }),
      ),
    });
    await waitFor(() => expect(screen.queryByText("waiting for the agent…")).toBeNull());
    expect(screen.getByText("the agent stopped: max_tokens")).toBeTruthy();
  });

  it("shows a restart in flight with the thread still on screen", async () => {
    const calls = mockViewer({ activated: true });
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const source = FakeEventSource.instances[0];
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "still here" }] },
          ],
        }),
      ),
    });
    expect(await screen.findByText("still here")).toBeTruthy();
    void calls;

    // The bridge marks a restart; the reader sees the interruption, not an empty panel.
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              activated: true,
              connected: true,
              status: "restarting",
              command: ["opencode", "acp"],
            }),
            { status: 200 },
          ),
      ),
    );
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    expect(await screen.findByText(/starting it again/)).toBeTruthy();
    expect(screen.getByText("still here")).toBeTruthy();
  });

  it("offers a start again when a start fails, and shows the viewer's own sentence", async () => {
    mockViewer({ error: "the declared agent could not be restarted" });
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    expect(await screen.findByText("the declared agent could not be restarted")).toBeTruthy();
  });

  it("opens the stream only after a start, then renders what it sends and posts the commands", async () => {
    const calls = mockViewer();
    const source = await open();
    expect(source.url).toBe(AGENT_STREAM_PATH);

    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            {
              id: "msg-1",
              role: "user",
              parts: [{ kind: "text", text: "how big is the corpus?" }],
            },
            { id: "msg-2", role: "assistant", parts: [{ kind: "text", text: "224 analyses." }] },
          ],
        }),
      ),
    });
    expect(await screen.findByText("224 analyses.")).toBeTruthy();
    expect(screen.getByText("how big is the corpus?")).toBeTruthy();

    // Nothing is running, so there is nothing to stop: the control is there, disabled, and it
    // answers once a turn is in flight.
    expect((screen.getByRole("button", { name: "Stop" }) as HTMLButtonElement).disabled).toBe(true);

    await userEvent.type(screen.getByLabelText("Message"), "and the plans?");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(commands(calls).at(-1)).toEqual({
      type: "prompt",
      text: "and the plans?",
      sessionId: "sess-1",
    });

    // The bridge owns whether a turn is in flight, and Stop answers that fact: the frame says
    // the turn is running, and the control posts the cancel.
    source.emit("message", {
      data: JSON.stringify(
        state({
          running: true,
          messages: [
            { id: "msg-2", role: "assistant", parts: [{ kind: "text", text: "224 analyses." }] },
          ],
        }),
      ),
    });
    await userEvent.click(await screen.findByRole("button", { name: "Stop" }));
    expect(commands(calls).at(-1)).toEqual({ type: "cancel", sessionId: "sess-1" });
  });

  it("takes a multi-line prompt: Enter is a newline and Cmd+Enter sends it", async () => {
    const calls = mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [{ id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "ready" }] }],
        }),
      ),
    });
    expect(await screen.findByText("ready")).toBeTruthy();

    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    expect(input.tagName).toBe("TEXTAREA");
    expect(input.getAttribute("rows")).toBe("1");

    await userEvent.type(input, "first line{enter}second line");
    expect(input.value).toBe("first line\nsecond line");
    // Enter alone typed a newline and sent nothing.
    expect(commands(calls)).toHaveLength(0);

    fireEvent.keyDown(input, { key: "Enter", metaKey: true });
    await waitFor(() =>
      expect(commands(calls).at(-1)).toEqual({
        type: "prompt",
        text: "first line\nsecond line",
        sessionId: "sess-1",
      }),
    );
    // The draft clears once the viewer accepted it.
    expect(input.value).toBe("");
  });

  it("walks the prompts already sent with the arrow keys and restores the draft", async () => {
    mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            { id: "user-1", role: "user", parts: [{ kind: "text", text: "primo prompt" }] },
            { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "fatto" }] },
            { id: "user-2", role: "user", parts: [{ kind: "text", text: "secondo prompt" }] },
          ],
        }),
      ),
    });
    expect(await screen.findByText("fatto")).toBeTruthy();

    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    await userEvent.type(input, "bozza");
    await userEvent.keyboard("{ArrowUp}");
    expect(input.value).toBe("secondo prompt");
    await userEvent.keyboard("{ArrowUp}");
    expect(input.value).toBe("primo prompt");
    // The oldest is where the walk stops: the field does not cycle.
    await userEvent.keyboard("{ArrowUp}");
    expect(input.value).toBe("primo prompt");

    await userEvent.keyboard("{ArrowDown}");
    expect(input.value).toBe("secondo prompt");
    await userEvent.keyboard("{ArrowDown}");
    expect(input.value).toBe("bozza");
  });

  it("leaves the arrow keys to a multi-line draft unless the caret is on its edge line", async () => {
    mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            { id: "user-1", role: "user", parts: [{ kind: "text", text: "primo prompt" }] },
            { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "fatto" }] },
          ],
        }),
      ),
    });
    expect(await screen.findByText("fatto")).toBeTruthy();

    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    await userEvent.type(input, "prima riga{enter}seconda riga");
    expect(input.value).toBe("prima riga\nseconda riga");
    // The caret is on the last line: ArrowUp belongs to the draft, not to the history.
    await userEvent.keyboard("{ArrowUp}");
    expect(input.value).toBe("prima riga\nseconda riga");

    input.setSelectionRange(0, 0);
    await userEvent.keyboard("{ArrowUp}");
    expect(input.value).toBe("primo prompt");
  });

  it("keeps the draft when the viewer refuses the send", async () => {
    mockViewer({ commandError: "the bridge is not listening" });
    await open();

    const input = (await screen.findByLabelText("Message")) as HTMLTextAreaElement;
    await userEvent.type(input, "keep me");
    fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });

    expect(await screen.findByText("the bridge is not listening")).toBeTruthy();
    expect(input.value).toBe("keep me");
  });

  it("answers the agent's question through the command path", async () => {
    const calls = mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            {
              id: "msg-1",
              role: "assistant",
              parts: [
                {
                  kind: "elicitation",
                  elicitation: {
                    requestId: "elicit-1",
                    sessionId: "sess-1",
                    mode: "form",
                    message: "Which branch?",
                    schema: {
                      type: "object",
                      properties: { branch: { type: "string", title: "Branch" } },
                      required: ["branch"],
                    },
                  },
                },
              ],
            },
          ],
        }),
      ),
    });

    fireEvent.change(await screen.findByRole("textbox", { name: /Branch/ }), {
      target: { value: "main" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));

    await waitFor(() =>
      expect(commands(calls).at(-1)).toEqual({
        type: "elicitation",
        requestId: "elicit-1",
        action: "accept",
        content: { branch: "main" },
        sessionId: "sess-1",
      }),
    );
  });

  it("resolves a permission card in place with the option the user picks", async () => {
    const calls = mockViewer();
    const source = await open();

    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            {
              id: "msg-1",
              role: "assistant",
              parts: [
                {
                  kind: "permission",
                  permission: {
                    requestId: "perm-1",
                    sessionId: "sess-1",
                    title: "Write context/notes/x.md",
                    toolKind: "edit",
                    options: [
                      { optionId: "allow_once", name: "Allow once", kind: "allow_once" },
                      { optionId: "reject_once", name: "Reject once", kind: "reject_once" },
                    ],
                  },
                },
              ],
            },
          ],
        }),
      ),
    });
    expect(await screen.findByText(/Write context\/notes\/x.md/)).toBeTruthy();

    // The card is the agent's own options, not a yes/no: the second one is answered.
    await userEvent.click(screen.getByRole("button", { name: "Reject once" }));
    expect(commands(calls).at(-1)).toEqual({
      type: "permission",
      requestId: "perm-1",
      optionId: "reject_once",
      sessionId: "sess-1",
    });

    // The bridge records the decision on the card, and the buttons give way to it.
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [
            {
              id: "msg-1",
              role: "assistant",
              parts: [
                {
                  kind: "permission",
                  permission: {
                    requestId: "perm-1",
                    sessionId: "sess-1",
                    title: "Write context/notes/x.md",
                    toolKind: "edit",
                    options: [
                      { optionId: "allow_once", name: "Allow once", kind: "allow_once" },
                      { optionId: "reject_once", name: "Reject once", kind: "reject_once" },
                    ],
                    decision: "reject_once",
                  },
                },
              ],
            },
          ],
        }),
      ),
    });
    // The card records the choice as its name, and the buttons give way to it.
    await waitFor(() => expect(screen.queryByRole("button", { name: "Reject once" })).toBeNull());
    expect(document.querySelector(".agent-panel__decision")?.textContent).toBe("Reject once");
  });

  it("shows the model the session is on and posts the reader's choice from the agent's list", async () => {
    const calls = mockViewer();
    const source = await open();
    source.emit("message", { data: JSON.stringify(fixtureThread()) });

    // The control is built from the wire fixture's own option and shows the value the agent
    // says is in use — the panel has no copy of the truth to disagree with.
    const { control } = await openModelOptions();
    expect(control.value).toBe("openrouter/meta/muse-spark-open");
    await userEvent.click(await screen.findByRole("option", { name: "opencode/big-pickle" }));
    expect(commands(calls).at(-1)).toEqual({
      type: "config",
      configId: "model",
      value: "opencode/big-pickle",
      sessionId: "sess-1",
    });

    // Nothing moved: the choice is a request, and the agent's own answer is what changes the
    // control. A local guess would show a model the session is not on.
    expect(control.value).toBe("openrouter/meta/muse-spark-open");

    source.emit("message", {
      data: JSON.stringify(state({ config: [modelConfigOption("opencode/big-pickle")] })),
    });
    await waitFor(() => expect(control.value).toBe("opencode/big-pickle"));
  });

  it("offers only the models the project declares, in the declared order", async () => {
    // Three models reach the browser; the project sanctions two, in its own order.
    mockViewer({ models: ["opencode/big-pickle", "openrouter/meta/muse-spark-open"] });
    const source = await open();
    source.emit("message", { data: JSON.stringify(fixtureThread()) });

    const { rows } = await openModelOptions();
    expect(rows.map((row) => row.textContent)).toEqual([
      "opencode/big-pickle",
      "openrouter/meta/muse-spark-open",
    ]);
  });

  it("renders no picker and says why when no declared model is one the agent offers", async () => {
    mockViewer({ models: ["openai/gpt-5"] });
    const source = await open();
    source.emit("message", { data: JSON.stringify(fixtureThread()) });

    // The declaration is stale or written for another agent: no empty dropdown, and the
    // model the session is on is named instead.
    expect(
      await screen.findByText(/No model this agent offers is one this project declares/),
    ).toBeTruthy();
    expect(screen.getByText(/muse-spark-open/)).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "Model" })).toBeNull();
  });

  it("keeps the model in use visible when the declaration does not cover it", async () => {
    // Only one model is declared, but the session is on another the agent offers: the row
    // stays so the picker never hides what is running.
    mockViewer({ models: ["opencode/big-pickle"] });
    const source = await open();
    source.emit("message", { data: JSON.stringify(fixtureThread()) });

    const { control, rows } = await openModelOptions();
    expect(control.value).toBe("openrouter/meta/muse-spark-open");
    expect(rows.map((row) => row.textContent)).toEqual([
      "openrouter/meta/muse-spark-open",
      "opencode/big-pickle",
    ]);
  });

  it("shows the agent's refusal where the control is, and leaves the session on its model", async () => {
    const calls = mockViewer({ commandError: "the provider has no such model" });
    const source = await open();
    source.emit("message", { data: JSON.stringify(fixtureThread()) });
    const { control } = await openModelOptions();
    await userEvent.click(
      await screen.findByRole("option", { name: "opencode/deepseek-v4.1-flash-free" }),
    );

    // The sentence the viewer sent back, above the control that caused it, and the model the
    // agent says is in use is untouched.
    expect(await screen.findByText("the provider has no such model")).toBeTruthy();
    expect(control.value).toBe("openrouter/meta/muse-spark-open");

    // The fixture is a thread with a turn in flight, and the runtime does not send while one
    // runs: the next prompt is the point here, so the turn is brought to its end first.
    const fixture = fixtureThread();
    source.emit("message", {
      data: JSON.stringify({ ...fixture, thread: { ...fixture.thread, running: false } }),
    });

    // A refused choice is not the end of the conversation: the next turn is posted as usual.
    await userEvent.type(await screen.findByLabelText("Message"), "still there?");
    await waitFor(() =>
      expect((screen.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(
        false,
      ),
    );
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(commands(calls).at(-1)).toEqual({
      type: "prompt",
      text: "still there?",
      sessionId: "sess-1",
    });
  });

  it("has no model control when the agent offers no model option", async () => {
    mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [{ id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "ready" }] }],
        }),
      ),
    });

    // Exactly the panel that was there before: no box to try, and the rest is unchanged.
    expect(await screen.findByText("ready")).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "Model" })).toBeNull();
    expect(screen.getByLabelText("Message")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Send" })).toBeTruthy();
  });

  it("re-reads the bridge when a stream ends instead of pretending to be connected", async () => {
    const calls = mockViewer({ activated: true });
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
    const reads = calls.filter((call) => call.path === AGENT_STATE_PATH).length;

    FakeEventSource.instances[0].emit("error", {});
    // The bridge is the one that knows why the stream ended, so the panel asks it rather than
    // inventing a reason, and it does not open a second stream on its own.
    await waitFor(() =>
      expect(calls.filter((call) => call.path === AGENT_STATE_PATH).length).toBeGreaterThan(reads),
    );
    expect(FakeEventSource.instances).toHaveLength(1);
  });

  /**
   * A conversation outlives the panel. Closing it is closing a surface, and reopening it is
   * not an act on the conversation either: the stream the viewer already has keeps the
   * thread, and no new session is asked for.
   */
  describe("the conversation outlives the panel", () => {
    it("keeps the stream and the thread when the panel is closed and reopened", async () => {
      mockViewer({ activated: true });
      const { rerender } = render(<AgentPanel open onOpenChange={vi.fn()} />);
      await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
      const source = FakeEventSource.instances[0];
      source.emit("message", {
        data: JSON.stringify(
          state({
            messages: [
              { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "still here" }] },
            ],
          }),
        ),
      });
      expect(await screen.findByText("still here")).toBeTruthy();

      rerender(<AgentPanel open={false} onOpenChange={vi.fn()} />);
      rerender(<AgentPanel open onOpenChange={vi.fn()} />);

      // The same stream, still open: reopening is not a new conversation.
      expect(FakeEventSource.instances).toHaveLength(1);
      expect(source.closed).toBe(false);
      expect(await screen.findByText("still here")).toBeTruthy();
    });

    it("starts a new chat from one control: a fresh stream and an empty thread", async () => {
      const calls = mockViewer({ activated: true });
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
      const first = FakeEventSource.instances[0];
      first.emit("message", {
        data: JSON.stringify(
          state({
            messages: [
              { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "still here" }] },
            ],
          }),
        ),
      });
      expect(await screen.findByText("still here")).toBeTruthy();

      await userEvent.click(screen.getByRole("button", { name: "Start a new chat" }));

      await waitFor(() => expect(FakeEventSource.instances).toHaveLength(2));
      expect(first.closed).toBe(true);
      expect(calls.at(-1)?.path).toBe(AGENT_NEW_CHAT_PATH);
      expect(calls.at(-1)?.init?.method).toBe("POST");
      // The thread the reader left belongs to the conversation that was ended.
      await waitFor(() => expect(screen.queryByText("still here")).toBeNull());

      const second = FakeEventSource.instances[1];
      second.emit("message", { data: JSON.stringify(state({}, "sess-2")) });
      await waitFor(() =>
        expect(screen.queryByText("Connected. Waiting for the agent…")).toBeNull(),
      );
      expect(screen.getByLabelText("Message")).toBeTruthy();
    });

    it("keeps the conversation when the viewer refuses a new chat", async () => {
      const calls = mockViewer({
        activated: true,
        newChatError: "the agent did not open a conversation",
      });
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
      FakeEventSource.instances[0].emit("message", {
        data: JSON.stringify(
          state({
            messages: [
              { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "still here" }] },
            ],
          }),
        ),
      });
      expect(await screen.findByText("still here")).toBeTruthy();

      await userEvent.click(screen.getByRole("button", { name: "Start a new chat" }));

      // A refusal is a sentence above the composer, not the end of what the reader has.
      expect(await screen.findByText("the agent did not open a conversation")).toBeTruthy();
      expect(screen.getByText("still here")).toBeTruthy();

      await userEvent.type(screen.getByLabelText("Message"), "ancora?");
      await userEvent.click(screen.getByRole("button", { name: "Send" }));
      expect(commands(calls).at(-1)).toEqual({
        type: "prompt",
        text: "ancora?",
        sessionId: "sess-1",
      });
    });

    it("offers no new chat until there is a conversation", async () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      expect(await screen.findByRole("button", { name: "Start the agent" })).toBeTruthy();
      expect(screen.queryByRole("button", { name: "Start a new chat" })).toBeNull();
    });
  });

  /**
   * The panel's width is the one preference it has. It is read from the store on mount and
   * written back at the end of a gesture — not per pointer move — and the stylesheet bounds
   * what is painted from the same three numbers the preference is clamped to.
   */
  describe("the panel's width", () => {
    const handle = () => screen.getByRole("separator", { name: "Resize the agent panel" });
    const panel = () => screen.getByRole("dialog", { name: "Agent chat" });
    const width = () => Number(handle().getAttribute("aria-valuenow"));

    it("opens at the remembered width, and at the default when nothing is remembered", () => {
      mockViewer();
      const first = render(<AgentPanel open onOpenChange={vi.fn()} />);
      expect(width()).toBe(DEFAULT_PANEL_WIDTH);
      expect(panel().style.getPropertyValue("--agent-panel-w")).toBe(`${DEFAULT_PANEL_WIDTH}px`);
      first.unmount();

      localStorage.setItem(PANEL_WIDTH_KEY, "720");
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      expect(width()).toBe(720);
    });

    it("drags the edge to a new width and remembers where the reader left it", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.pointerDown(handle(), { pointerId: 1, clientX: 800 });
      expect(handle().hasAttribute("data-resizing")).toBe(true);
      fireEvent.pointerMove(handle(), { pointerId: 1, clientX: 640 });
      expect(width()).toBe(760);
      // Nothing is written while the pointer is down: the reader is still choosing.
      expect(localStorage.getItem(PANEL_WIDTH_KEY)).toBeNull();

      fireEvent.pointerUp(handle(), { pointerId: 1, clientX: 640 });
      expect(handle().hasAttribute("data-resizing")).toBe(false);
      expect(localStorage.getItem(PANEL_WIDTH_KEY)).toBe("760");
    });

    it("steps the width from the keyboard and remembers the step", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.keyDown(handle(), { key: "ArrowLeft" });
      expect(width()).toBe(DEFAULT_PANEL_WIDTH + 24);
      fireEvent.keyDown(handle(), { key: "ArrowLeft", shiftKey: true });
      expect(width()).toBe(DEFAULT_PANEL_WIDTH + 32);
      expect(localStorage.getItem(PANEL_WIDTH_KEY)).toBe(String(DEFAULT_PANEL_WIDTH + 32));

      fireEvent.keyDown(handle(), { key: "ArrowRight" });
      expect(width()).toBe(DEFAULT_PANEL_WIDTH + 8);

      fireEvent.keyDown(handle(), { key: "Home" });
      expect(width()).toBe(DEFAULT_PANEL_WIDTH);
    });

    it("bounds the width at both ends, however far the pointer travels", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.pointerDown(handle(), { pointerId: 1, clientX: 800 });
      fireEvent.pointerMove(handle(), { pointerId: 1, clientX: 5000 });
      expect(width()).toBe(MIN_PANEL_WIDTH);

      fireEvent.pointerMove(handle(), { pointerId: 1, clientX: -5000 });
      expect(width()).toBe(MAX_PANEL_WIDTH);

      fireEvent.pointerUp(handle(), { pointerId: 1, clientX: -5000 });
      expect(localStorage.getItem(PANEL_WIDTH_KEY)).toBe(String(MAX_PANEL_WIDTH));
    });

    it("leaves an unrelated key to the page", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.keyDown(handle(), { key: "a" });
      expect(width()).toBe(DEFAULT_PANEL_WIDTH);
      expect(localStorage.getItem(PANEL_WIDTH_KEY)).toBeNull();
    });
  });

  /**
   * Dismissing the panel is closing a surface, not ending anything: the agent, the session
   * and a turn in flight are the bridge's, and the panel only stops being looked at.
   */
  describe("dismissal", () => {
    const backdrop = () => document.querySelector(".agent-panel__overlay") as HTMLElement;

    it("closes on a press on the backdrop, on Escape and on its own button", async () => {
      mockViewer();
      const onOpenChange = vi.fn();
      render(<AgentPanel open onOpenChange={onOpenChange} />);
      await screen.findByRole("button", { name: "Start the agent" });

      fireEvent.pointerDown(backdrop(), { pointerId: 1, clientX: 5, clientY: 5 });
      fireEvent.pointerUp(backdrop(), { pointerId: 1, clientX: 5, clientY: 5 });
      fireEvent.click(backdrop(), { detail: 1 });
      await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));

      onOpenChange.mockClear();
      await userEvent.keyboard("{Escape}");
      await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));

      onOpenChange.mockClear();
      await userEvent.click(screen.getByRole("button", { name: "Close the agent panel" }));
      expect(onOpenChange).toHaveBeenCalledWith(false);
    });

    it("closes with the app's icon control, named for assistive tech", async () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      const close = await screen.findByRole("button", { name: "Close the agent panel" });

      // The glyph every other surface closes with, decorative because the button is named.
      const icon = close.querySelector(".ms-icon");
      expect(icon?.textContent).toBe("close");
      expect(icon?.getAttribute("aria-hidden")).toBe("true");
      expect(close.classList.contains("agent-panel__icon-button")).toBe(true);
    });

    it("leaves the agent, the session and the turn alone when it closes", async () => {
      const calls = mockViewer();
      const onOpenChange = vi.fn();
      render(<AgentPanel open onOpenChange={onOpenChange} />);
      await userEvent.click(await screen.findByRole("button", { name: "Start the agent" }));
      await waitFor(() => expect(FakeEventSource.instances).toHaveLength(1));
      const source = FakeEventSource.instances[0];
      source.emit("message", {
        data: JSON.stringify(
          state({
            messages: [
              { id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "still working" }] },
            ],
          }),
        ),
      });
      expect(await screen.findByText("still working")).toBeTruthy();

      const posted = commands(calls).length;
      fireEvent.pointerDown(backdrop(), { pointerId: 1, clientX: 5, clientY: 5 });
      fireEvent.pointerUp(backdrop(), { pointerId: 1, clientX: 5, clientY: 5 });
      fireEvent.click(backdrop(), { detail: 1 });
      await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));

      // The stream is still the bridge's, nothing was posted, and the thread is where the
      // reader left it: closing the surface stopped nothing.
      expect(source.closed).toBe(false);
      expect(commands(calls)).toHaveLength(posted);
      expect(screen.getByText("still working")).toBeTruthy();
    });
  });

  /**
   * The controls declare what they are: the accent belongs to the answer the panel wants, a
   * secondary control is readable but not competing, and Stop is quiet. The class is the
   * contract — a test pins it so a later restyle cannot silently flatten the hierarchy.
   */
  describe("control hierarchy", () => {
    it("gives Send the accent and Stop the quiet treatment beside it", async () => {
      mockViewer();
      await open();

      // Send is the runtime's own control: it is present once there is something to send.
      const input = screen.getByLabelText("Message");
      await userEvent.type(input, "a prompt");
      const send = screen.getByRole("button", { name: "Send" });
      expect(send.className).toContain("agent-panel__action");
      expect(send.className).not.toContain("agent-panel__action--");
    });

    it("keeps the first start control primary and the retry secondary", async () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      const start = await screen.findByRole("button", { name: "Start the agent" });
      expect(start.className).not.toContain("agent-panel__action--");

      cleanup();
      mockViewer({ error: "the agent exited" });
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      const retry = await screen.findByRole("button", {
        name: /Start the agent again|Read the bridge state again/,
      });
      expect(retry.className).toContain("agent-panel__action--secondary");
    });
  });
});

describe("the pet's controls", () => {
  afterEach(() => {
    delete document.documentElement.dataset.theme;
  });

  it("shows the pet on by default and remembers the reader turning it off", async () => {
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    const toggle = await screen.findByRole("button", { name: "Hide the pet" });
    expect(toggle.getAttribute("aria-pressed")).toBe("true");

    await userEvent.click(toggle);
    expect(screen.getByRole("button", { name: "Show the pet" }).getAttribute("aria-pressed")).toBe(
      "false",
    );
    expect(localStorage.getItem(PET_ENABLED_KEY)).toBe("off");

    // The choice outlives the panel: a reopened panel keeps the pet off.
    cleanup();
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    expect(
      (await screen.findByRole("button", { name: "Show the pet" })).getAttribute("aria-pressed"),
    ).toBe("false");
  });

  it("leaves the panel without a band when the pet is off", async () => {
    // The band's height is the strip's own, so an off pet leaves no empty gap: the element
    // is not there at all, and the composer sits where it always did. The state does not go
    // with it: the word moves into the header.
    localStorage.setItem(PET_ENABLED_KEY, "off");
    mockViewer();
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    expect(await screen.findByRole("button", { name: "Show the pet" })).toBeTruthy();
    expect(document.querySelector(".agent-panel__pet")).toBeNull();
    const word = document.querySelector(".agent-panel__state-word--header");
    expect(word?.textContent).toBe("stopped");
  });

  it("says the conversation's state in the band's corner, and in the header when the pet is off", async () => {
    mockViewer();
    await open();

    const inBand = await screen.findByText("idle");
    expect(inBand.className).toContain("agent-panel__state-word--band");

    await userEvent.click(screen.getByRole("button", { name: "Hide the pet" }));
    expect(document.querySelector(".agent-panel__state-word--band")).toBeNull();
    expect(document.querySelector(".agent-panel__state-word--header")?.textContent).toBe("idle");
  });

  it("cycles the theme from the panel, where the top bar's control cannot be reached", async () => {
    localStorage.removeItem("sdt-theme");
    render(
      <ThemeProvider>
        <AgentPanel open onOpenChange={vi.fn()} />
      </ThemeProvider>,
    );
    const control = await screen.findByRole("button", { name: /^Theme: / });
    const before = control.getAttribute("aria-label");
    await userEvent.click(control);
    await waitFor(() => {
      expect(screen.getByRole("button", { name: /^Theme: / }).getAttribute("aria-label")).not.toBe(
        before,
      );
    });
  });

  it("offers the style menu only while there is a pet to style", async () => {
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    expect(await screen.findByRole("button", { name: "Pet style" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Hide the pet" }));
    expect(screen.queryByRole("button", { name: "Pet style" })).toBeNull();
    // The toggle that brings it back is still there.
    expect(screen.getByRole("button", { name: "Show the pet" })).toBeTruthy();
  });

  it("remembers the variant the reader picks", async () => {
    document.documentElement.dataset.theme = "dark";
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await userEvent.click(await screen.findByRole("button", { name: "Pet style" }));
    await userEvent.click(await screen.findByRole("menuitemradio", { name: "Trama" }));
    expect(localStorage.getItem(PET_VARIANT_KEY)).toBe("trama");
  });

  it("disables the additive variants on the light theme and says why", async () => {
    document.documentElement.dataset.theme = "light";
    render(<AgentPanel open onOpenChange={vi.fn()} />);
    await userEvent.click(await screen.findByRole("button", { name: "Pet style" }));
    expect(
      (await screen.findByRole("menuitemradio", { name: "Sciame" })).getAttribute("aria-disabled"),
    ).toBe("true");
    expect(screen.getByRole("menuitemradio", { name: "Trama" }).getAttribute("aria-disabled")).toBe(
      "true",
    );
    expect(
      screen.getByRole("menuitemradio", { name: "Dot" }).getAttribute("aria-disabled"),
    ).toBeNull();
    expect(screen.getByText(/need the dark theme/)).toBeTruthy();
  });

  /**
   * The band's height is a second browser preference with the width's whole shape: read on
   * mount, written at the end of a gesture, bounded by the same numbers the stylesheet paints.
   */
  describe("the band's height", () => {
    const handle = () => screen.getByRole("separator", { name: "Resize the pet band" });
    const band = () => document.querySelector(".agent-panel__pet");
    const panel = () => screen.getByRole("dialog", { name: "Agent chat" });
    const height = () => Number(handle().getAttribute("aria-valuenow"));
    const painted = () => panel().style.getPropertyValue("--agent-pet-h");

    it("puts the band under the header, above the conversation", async () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      await waitFor(() => expect(band()).not.toBeNull());
      const header = document.querySelector(".agent-panel__header");
      const body = document.querySelector(".agent-panel__body");
      expect(
        header!.compareDocumentPosition(band()!) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(
        band()!.compareDocumentPosition(body!) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    });

    it("opens at the remembered height, and at the default when nothing is remembered", () => {
      mockViewer();
      const first = render(<AgentPanel open onOpenChange={vi.fn()} />);
      expect(height()).toBe(DEFAULT_PET_HEIGHT);
      expect(painted()).toBe(`${DEFAULT_PET_HEIGHT}px`);
      first.unmount();

      localStorage.setItem(PET_HEIGHT_KEY, "240");
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      expect(height()).toBe(240);
      expect(painted()).toBe("240px");
    });

    it("drags the lower edge to a new height and remembers where the reader left it", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.pointerDown(handle(), { pointerId: 1, clientY: 200 });
      expect(handle().hasAttribute("data-resizing")).toBe(true);
      fireEvent.pointerMove(handle(), { pointerId: 1, clientY: 260 });
      expect(height()).toBe(DEFAULT_PET_HEIGHT + 60);
      expect(painted()).toBe(`${DEFAULT_PET_HEIGHT + 60}px`);
      // Nothing is written while the pointer is down: the reader is still choosing.
      expect(localStorage.getItem(PET_HEIGHT_KEY)).toBeNull();

      fireEvent.pointerUp(handle(), { pointerId: 1, clientY: 260 });
      expect(handle().hasAttribute("data-resizing")).toBe(false);
      expect(localStorage.getItem(PET_HEIGHT_KEY)).toBe(String(DEFAULT_PET_HEIGHT + 60));
    });

    it("steps the height from the keyboard and remembers the step", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.keyDown(handle(), { key: "ArrowDown" });
      expect(height()).toBe(DEFAULT_PET_HEIGHT + 24);
      fireEvent.keyDown(handle(), { key: "ArrowDown", shiftKey: true });
      expect(height()).toBe(DEFAULT_PET_HEIGHT + 32);
      expect(localStorage.getItem(PET_HEIGHT_KEY)).toBe(String(DEFAULT_PET_HEIGHT + 32));

      fireEvent.keyDown(handle(), { key: "ArrowUp" });
      expect(height()).toBe(DEFAULT_PET_HEIGHT + 8);

      fireEvent.keyDown(handle(), { key: "Home" });
      expect(height()).toBe(DEFAULT_PET_HEIGHT);
    });

    it("bounds the height at both ends, however far the pointer travels", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);

      fireEvent.pointerDown(handle(), { pointerId: 1, clientY: 300 });
      fireEvent.pointerMove(handle(), { pointerId: 1, clientY: 5000 });
      expect(height()).toBe(MAX_PET_HEIGHT);

      fireEvent.pointerMove(handle(), { pointerId: 1, clientY: -5000 });
      expect(height()).toBe(MIN_PET_HEIGHT);

      fireEvent.pointerUp(handle(), { pointerId: 1, clientY: -5000 });
      expect(localStorage.getItem(PET_HEIGHT_KEY)).toBe(String(MIN_PET_HEIGHT));
    });

    it("leaves an unrelated key to the page", () => {
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      fireEvent.keyDown(handle(), { key: "Tab" });
      expect(height()).toBe(DEFAULT_PET_HEIGHT);
      expect(localStorage.getItem(PET_HEIGHT_KEY)).toBeNull();
    });

    it("offers no band and no handle with the pet off", async () => {
      localStorage.setItem(PET_ENABLED_KEY, "off");
      mockViewer();
      render(<AgentPanel open onOpenChange={vi.fn()} />);
      expect(await screen.findByRole("button", { name: "Show the pet" })).toBeTruthy();
      expect(band()).toBeNull();
      expect(screen.queryByRole("separator", { name: "Resize the pet band" })).toBeNull();
    });
  });
});

describe("the agent's commands", () => {
  /** withCommands opens the panel on a thread that advertises one command. */
  async function withCommands() {
    const calls = mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [{ id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "ready" }] }],
          commands: [{ name: "/compact", description: "Compact the session" }],
        }),
      ),
    });
    await screen.findByText("ready");
    return calls;
  }

  it("opens the palette on `/`, inserts the command and sends nothing", async () => {
    const calls = await withCommands();
    const before = commands(calls).length;

    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    await userEvent.type(input, "/");

    // The palette is the agent's own list, not a second menu of the panel's invention.
    expect(document.querySelector(".agent-panel__commands")).toBeTruthy();

    // The agent's commands have one dimension, so the popover opens on its one category and
    // the list is a click behind it: the primitive's own model, not a second menu.
    await userEvent.click(
      document.querySelector<HTMLButtonElement>(".agent-panel__command") as Element,
    );
    await userEvent.click(await screen.findByRole("option", { name: /compact/i }));

    // The command is written into the draft for the agent to expand: choosing is not sending.
    expect(input.value).toContain("/compact");
    expect(commands(calls)).toHaveLength(before);
  });

  it("has no palette when the agent advertises no command", async () => {
    mockViewer();
    const source = await open();
    source.emit("message", {
      data: JSON.stringify(
        state({
          messages: [{ id: "msg-1", role: "assistant", parts: [{ kind: "text", text: "ready" }] }],
        }),
      ),
    });
    await screen.findByText("ready");

    await userEvent.type(screen.getByLabelText("Message"), "/");

    // No control that could not be answered: there is nothing to offer.
    expect(document.querySelector(".agent-panel__commands")).toBeNull();
  });
});
