// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider } from "./ThemeProvider";
import { TopBar } from "./TopBar";
import { currentReadingPrefs, resetReadingPrefs } from "../lib/readingPrefs";

function renderTopBar(initial: string) {
  function RouteProbe() {
    const location = useLocation();
    return <span data-testid="route">{location.pathname}</span>;
  }
  render(
    <ThemeProvider>
      <MemoryRouter initialEntries={[initial]}>
        <TopBar onOpenSearch={vi.fn()} onOpenAgent={vi.fn()} />
        <RouteProbe />
      </MemoryRouter>
    </ThemeProvider>,
  );
}

afterEach(() => {
  cleanup();
  resetReadingPrefs();
  localStorage.clear();
});

describe("TopBar", () => {
  it("offers the agent panel from the actions row", async () => {
    const onOpenAgent = vi.fn();
    render(
      <ThemeProvider>
        <MemoryRouter initialEntries={["/docs"]}>
          <TopBar onOpenSearch={vi.fn()} onOpenAgent={onOpenAgent} />
        </MemoryRouter>
      </ThemeProvider>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Chat with an agent" }));
    expect(onOpenAgent).toHaveBeenCalledTimes(1);
  });

  it("renders the SDT brand mark", () => {
    renderTopBar("/docs");
    expect(screen.getByRole("img", { name: "SDT" }).getAttribute("src")).toBe("/sdt-logo.svg");
  });

  it("shows the three named navigation menus beside standalone Dashboard", async () => {
    renderTopBar("/docs");
    const nav = screen.getByRole("navigation", { name: "Primary" });
    expect(nav.querySelector('a[href="/dashboard"]')).toBeTruthy();
    expect(screen.getByRole("button", { name: /Project/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Knowledge/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Agent/ })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: /Project/ }));
    expect(await screen.findByRole("menuitemradio", { name: "Documents" })).toBeTruthy();
    expect(screen.getByRole("menuitemradio", { name: "Map" })).toBeTruthy();
  });

  it("marks the parent navigation menu active for its current route", () => {
    renderTopBar("/knowledge/wiki/graph");
    expect(screen.getByRole("button", { name: /Knowledge/ }).getAttribute("aria-current")).toBe(
      "page",
    );
  });

  it("opens menus with the keyboard and closes with Escape returning focus", async () => {
    renderTopBar("/project/docs");
    const trigger = screen.getByRole("button", { name: /Project/ });
    trigger.focus();
    await userEvent.keyboard("{Enter}");
    expect(await screen.findByRole("menuitemradio", { name: "Documents" })).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(trigger));
  });

  it("keeps Project and Knowledge Documents on distinct routes", async () => {
    renderTopBar("/project/docs/map");
    await userEvent.click(screen.getByRole("button", { name: /Knowledge/ }));
    await userEvent.click(screen.getByRole("menuitemradio", { name: "Documents" }));
    await waitFor(() => expect(screen.getByTestId("route").textContent).toBe("/knowledge/docs"));
    cleanup();
    renderTopBar("/knowledge/docs");
    await userEvent.click(screen.getByRole("button", { name: /Project/ }));
    await userEvent.click(screen.getByRole("menuitemradio", { name: "Documents" }));
    await waitFor(() => expect(screen.getByTestId("route").textContent).toBe("/project/docs"));
  });

  it("opens the reading settings from the top bar and applies them", async () => {
    renderTopBar("/docs");
    await userEvent.click(screen.getByRole("button", { name: "Reading settings" }));
    const largest = await screen.findByRole("button", { name: "Text size: Largest" });
    expect(
      screen.getByRole("button", { name: "Text size: Default" }).getAttribute("aria-pressed"),
    ).toBe("true");

    await userEvent.click(largest);
    await waitFor(() => expect(currentReadingPrefs().fontScale).toBe(1.3));
    expect(document.documentElement.style.getPropertyValue("--reading-scale")).toBe("1.3");

    const measure = screen.getByRole("switch", { name: /Limit line length/ });
    await userEvent.click(measure);
    await waitFor(() => expect(currentReadingPrefs().measureOn).toBe(false));
    expect(document.documentElement.style.getPropertyValue("--reading-measure")).toBe("100%");
  });

  it("keeps the settings dialog labelled and keyboard reachable", async () => {
    renderTopBar("/docs");
    const trigger = screen.getByRole("button", { name: "Reading settings" });
    trigger.focus();
    expect(document.activeElement).toBe(trigger);
    await userEvent.keyboard("{Enter}");
    expect(await screen.findByRole("dialog", { name: "Reading settings" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "Text size" })).toBeTruthy();
  });
});
