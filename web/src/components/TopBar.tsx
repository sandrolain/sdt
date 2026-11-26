import { NavLink, useLocation } from "react-router-dom";
import { Button, Menu, MenuItem, MenuTrigger, Popover } from "react-aria-components";
import { useNavigate } from "react-router-dom";
import { Icon } from "../lib/icon";
import { THEME_ICON, THEME_LABEL } from "../lib/theme";
import { useTheme } from "../lib/useTheme";
import { ReadingSettings } from "./ReadingSettings";
import { documentScopeAtPath } from "../lib/documentRoutes";

interface TopBarProps {
  onOpenSearch: () => void;
  onOpenAgent: () => void;
}

const IS_MAC =
  typeof navigator !== "undefined" &&
  /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

export function TopBar({ onOpenSearch, onOpenAgent }: TopBarProps) {
  const { pref, cycle } = useTheme();
  const { pathname, search } = useLocation();
  const navigate = useNavigate();
  const routeScope = documentScopeAtPath(pathname);
  const scope = routeScope ?? new URLSearchParams(search).get("scope");
  const knowledge =
    scope === "knowledge" ||
    pathname.startsWith("/knowledge/") ||
    pathname.startsWith("/wiki/") ||
    pathname.startsWith("/learn/");
  const project =
    routeScope === "project" ||
    ((pathname === "/docs" || pathname.startsWith("/docs/")) && !knowledge);
  const activeGroup =
    pathname === "/agent/delegation" || pathname === "/delegation"
      ? "Agent"
      : knowledge
        ? "Knowledge"
        : project || pathname.startsWith("/project/")
          ? "Project"
          : "";
  const groups = {
    Project: [
      { label: "Documents", to: "/project/docs" },
      { label: "Map", to: "/project/map" },
      { label: "Gallery", to: "/project/gallery" },
      { label: "Timeline", to: "/project/timeline" },
      { label: "Kanban", to: "/project/kanban" },
    ],
    Knowledge: [
      { label: "Documents", to: "/knowledge/docs" },
      { label: "Graph", to: "/knowledge/wiki/graph" },
      { label: "Board", to: "/knowledge/wiki/board" },
    ],
    Agent: [{ label: "Delegation", to: "/agent/delegation" }],
  };
  return (
    <header className="top-bar">
      <div className="top-bar__brand">
        <img src="/sdt-logo.svg" alt="SDT" className="top-bar__logo" />
        <span>sdt viewer</span>
      </div>
      <nav className="top-bar__tabs" aria-label="Primary">
        <div className="top-bar__group">
          <NavLink
            to="/dashboard"
            end
            className={({ isActive }) => `top-bar__tab${isActive ? " is-active" : ""}`}
          >
            <Icon name="dashboard" />
            Dashboard
          </NavLink>
        </div>
        {(Object.keys(groups) as (keyof typeof groups)[]).map((name) => (
          <MenuTrigger key={name}>
            <Button
              className={`top-bar__tab top-bar__menu-trigger${activeGroup === name ? " is-active" : ""}`}
              aria-current={activeGroup === name ? "page" : undefined}
            >
              {name}
              <Icon name="expand_more" />
            </Button>
            <Popover className="top-bar__menu-popover" placement="bottom" offset={4}>
              <Menu
                className="top-bar__menu"
                aria-label={`${name} navigation`}
                selectedKeys={[
                  [...groups[name]].find(
                    (item) =>
                      pathname === item.to ||
                      (item.label === "Documents" && pathname.startsWith(`${item.to}/`)) ||
                      (item.to === "/knowledge/wiki/board" &&
                        pathname.startsWith("/knowledge/wiki/board/")),
                  )?.to ?? "",
                ]}
                selectionMode="single"
                onAction={(key) => navigate(String(key))}
              >
                {groups[name].map((item) => (
                  <MenuItem key={item.to} id={item.to} className="top-bar__menu-item">
                    {item.label}
                  </MenuItem>
                ))}
              </Menu>
            </Popover>
          </MenuTrigger>
        ))}
      </nav>
      <div className="top-bar__actions">
        <button
          type="button"
          className="search-trigger"
          onClick={onOpenSearch}
          aria-label="Search the corpus"
        >
          <span>Search</span>
          <kbd className="search-trigger__kbd">{IS_MAC ? "⌘K" : "Ctrl K"}</kbd>
        </button>
        {/* The agent panel opens over whatever screen is showing, so this entry is the
            trigger for a panel rather than a link to a route — the same shape as the
            search trigger beside it, and the same shared look. */}
        <button
          type="button"
          className="search-trigger"
          onClick={onOpenAgent}
          aria-label="Chat with an agent"
        >
          <span>Chat</span>
          <kbd className="search-trigger__kbd">{IS_MAC ? "⌘J" : "Ctrl J"}</kbd>
        </button>
        <ReadingSettings />
        <button
          type="button"
          className="theme-toggle"
          onClick={cycle}
          aria-label={`Theme: ${pref}, click to change`}
          title={`Theme: ${pref} — click to cycle`}
        >
          <span className="ms-icon" aria-hidden="true">
            {THEME_ICON[pref] ?? "contrast"}
          </span>
          <span>{THEME_LABEL(pref)}</span>
        </button>
      </div>
    </header>
  );
}
