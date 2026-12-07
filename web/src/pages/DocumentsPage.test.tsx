// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { DocumentsPage } from "./DocumentsPage";
import { OpenDocsProvider } from "../components/OpenDocsProvider";
import { resetWikiIndexCache } from "../lib/wikiIndexLoader";
import { clearPreviewCache } from "../lib/preview";
import { useOpenDocs } from "../lib/openDocsContext";

const DOCS: Record<string, { path: string; frontmatter: string; markdown: string }> = {
  "context/a.md": {
    path: "context/a.md",
    frontmatter: "---\nkind: notes\ntitle: Alpha\n---\n",
    markdown: "# Alpha\n\nAlpha body text. See [Go B](b.md).",
  },
  "context/b.md": {
    path: "context/b.md",
    frontmatter: "---\nkind: notes\ntitle: Beta\n---\n",
    markdown: "# Beta\n\nBeta body text.",
  },
};

function mockFetch() {
  globalThis.fetch = vi.fn((url: string) => {
    if (url === "/api/tree") {
      return Promise.resolve({ ok: true, json: () => Promise.resolve({ entries: [] }) });
    }
    const query = url.includes("?") ? url.slice(url.indexOf("?") + 1) : "";
    const path = decodeURIComponent(new URLSearchParams(query).get("path") ?? "");
    return Promise.resolve({ ok: true, json: () => Promise.resolve(DOCS[path] ?? {}) });
  }) as unknown as typeof fetch;
}

function DocsRouteProbe() {
  const location = useLocation();
  const navigate = useNavigate();
  const docs = useOpenDocs();
  return (
    <>
      <button onClick={() => docs.open("context/wiki/a.md")}>Open knowledge</button>
      <button onClick={() => docs.open("context/analysis/b.md")}>Open project</button>
      <button onClick={() => docs.activate("context/wiki/a.md")}>Activate knowledge</button>
      <button onClick={() => docs.close("context/analysis/b.md")}>Close project</button>
      <button onClick={() => navigate(-1)}>Back</button>
      <button onClick={() => navigate(1)}>Forward</button>
      <span data-testid="route">
        {location.pathname}
        {location.search}
        {location.hash}
      </span>
      <span data-testid="active-doc">{docs.state.active}</span>
    </>
  );
}

beforeEach(() => {
  resetWikiIndexCache();
  clearPreviewCache();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("DocumentsPage", () => {
  it.each([
    [
      "/docs/wiki/a.md?view=full#section",
      "/knowledge/docs/context/wiki/a.md?view=full#section",
      "context/wiki/a.md",
    ],
    [
      "/docs/context/wiki/a.md?view=full#section",
      "/knowledge/docs/context/wiki/a.md?view=full#section",
      "context/wiki/a.md",
    ],
    [
      "/docs/analysis/a.md?view=full#section",
      "/project/docs/context/analysis/a.md?view=full#section",
      "context/analysis/a.md",
    ],
    [
      "/docs/context/analysis/a.md?view=full#section",
      "/project/docs/context/analysis/a.md?view=full#section",
      "context/analysis/a.md",
    ],
  ])("canonicalizes legacy route %s", async (legacyRoute, canonicalRoute, documentPath) => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={[legacyRoute]}>
        <OpenDocsProvider>
          <DocsRouteProbe />
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await waitFor(() => expect(screen.getByTestId("route").textContent).toBe(canonicalRoute));
    expect(screen.getByTestId("active-doc").textContent).toBe(documentPath);
  });

  it("replaces legacy history and settles unknown paths on the canonical route", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/dashboard", "/docs/missing.md?view=full#section"]}>
        <OpenDocsProvider>
          <DocsRouteProbe />
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await waitFor(() =>
      expect(screen.getByTestId("route").textContent).toBe(
        "/project/docs/context/missing.md?view=full#section",
      ),
    );
    await userEvent.click(screen.getByText("Back"));
    expect(screen.getByTestId("route").textContent).toBe("/dashboard");
  });

  it("keeps each document scope through tab activation, close, back and forward", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/knowledge/docs"]}>
        <OpenDocsProvider>
          <DocsRouteProbe />
        </OpenDocsProvider>
      </MemoryRouter>,
    );
    const route = () => screen.getByTestId("route").textContent;
    await userEvent.click(screen.getByText("Open knowledge"));
    expect(route()).toBe("/knowledge/docs/context/wiki/a.md");
    await userEvent.click(screen.getByText("Open project"));
    expect(route()).toBe("/project/docs/context/analysis/b.md");
    await userEvent.click(screen.getByText("Activate knowledge"));
    expect(route()).toBe("/knowledge/docs/context/wiki/a.md");
    await userEvent.click(screen.getByText("Close project"));
    expect(route()).toBe("/knowledge/docs/context/wiki/a.md");
    await userEvent.click(screen.getByText("Back"));
    expect(route()).toBe("/project/docs/context/analysis/b.md");
    await userEvent.click(screen.getByText("Forward"));
    expect(route()).toBe("/knowledge/docs/context/wiki/a.md");
  });

  it("opens a body link as a new tab and activates it", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/docs/context/a.md"]}>
        <OpenDocsProvider>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await screen.findByText(/Alpha body text/);
    await userEvent.click(screen.getByText("Go B"));
    expect(await screen.findByText(/Beta body text/)).toBeTruthy();
    const tabs = screen
      .getAllByRole("tab")
      .map((t) => t.querySelector(".dock-doc-tab__label")?.textContent)
      .filter(Boolean);
    expect(tabs).toEqual(["A", "B"]);
  });

  it("shows a courtesy notice until a document opens, then clears it", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/docs"]}>
        <OpenDocsProvider>
          <Link to="/docs/context/a.md">open a</Link>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    expect(await screen.findByText(/No open documents/)).toBeTruthy();
    await userEvent.click(screen.getByText("open a"));
    expect(await screen.findByText(/Alpha body text/)).toBeTruthy();
    expect(screen.queryByText(/No open documents/)).toBeNull();
  });

  it("opens the find-in-document bar with Cmd/Ctrl+F and highlights matches", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/docs/context/a.md"]}>
        <OpenDocsProvider>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await screen.findByText(/Alpha body text/);
    fireEvent.keyDown(window, { key: "f", ctrlKey: true });
    const input = await screen.findByRole("textbox", { name: "Find in document" });
    await userEvent.type(input, "Alpha body");
    await waitFor(() => {
      const hits = document.querySelectorAll("mark.find-hit");
      expect(hits.length).toBeGreaterThan(0);
    });
    fireEvent.keyDown(input, { key: "Escape" });
    await waitFor(() =>
      expect(screen.queryByRole("textbox", { name: "Find in document" })).toBeNull(),
    );
  });

  it("closes every tab with the close-all action", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/docs/context/a.md"]}>
        <OpenDocsProvider>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await screen.findByText(/Alpha body text/);
    await userEvent.click(screen.getByRole("button", { name: "Close all documents" }));
    expect(await screen.findByText(/No open documents/)).toBeTruthy();
  });

  it("closes the active tab with Cmd/Ctrl+W", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/docs/context/a.md"]}>
        <OpenDocsProvider>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await screen.findByText(/Alpha body text/);
    fireEvent.keyDown(window, { key: "w", ctrlKey: true });
    expect(await screen.findByText(/No open documents/)).toBeTruthy();
  });

  it("updates the document panel when the route changes", async () => {
    mockFetch();
    render(
      <MemoryRouter initialEntries={["/docs/context/a.md"]}>
        <OpenDocsProvider>
          <Link to="/docs/context/b.md">go b</Link>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    expect(await screen.findByText(/Alpha body text/)).toBeTruthy();
    await userEvent.click(screen.getByText("go b"));
    expect(await screen.findByText(/Beta body text/)).toBeTruthy();
  });

  it("uses the static fallback workspace, with no dockview tab groups", async () => {
    mockFetch();
    const { container } = render(
      <MemoryRouter initialEntries={["/docs/context/a.md"]}>
        <OpenDocsProvider>
          <Routes>
            <Route path="*" element={<DocumentsPage />} />
          </Routes>
        </OpenDocsProvider>
      </MemoryRouter>,
    );

    await screen.findByText(/Alpha body text/);
    expect(container.querySelector(".dock-layout--fallback")).toBeTruthy();
    // no dockview shell means no theme/tab-group machinery under test
    expect(container.querySelector(".dv-shell")).toBeNull();
  });
});
