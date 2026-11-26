import { Suspense, lazy, useEffect, useState } from "react";
import { Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { TopBar } from "./components/TopBar";
import { ThemeProvider } from "./components/ThemeProvider";
import { SearchPalette } from "./components/SearchPalette";
import { AgentPanel } from "./components/AgentPanel";
import { DocumentsPage } from "./pages/DocumentsPage";
import { WikiPage } from "./pages/WikiPage";
import { LearnPage } from "./pages/LearnPage";
import { DelegationPage } from "./pages/DelegationPage";
import { WikiBoardView } from "./components/WikiBoardView";
import { WikiPageDetail } from "./components/WikiPageDetail";
import { OpenDocsProvider } from "./components/OpenDocsProvider";
import { applyLiveChange, connectLiveUpdates } from "./lib/liveUpdates";
import { applyReadingPrefs, currentReadingPrefs } from "./lib/readingPrefs";
import { isAgentPanelKey } from "./lib/agent";
import { requestTreeFocus } from "./lib/treeFocus";
import { isTreeFocusKey } from "./lib/treeKeyboard";

// The ported three.js graph engine (ADR-0024) is heavy and only needed on the
// graph and map routes; lazy-load them so `three` stays out of the entry chunk.
const WikiGraphView = lazy(() =>
  import("./components/WikiGraphView").then((m) => ({ default: m.WikiGraphView })),
);
const SemanticMapView = lazy(() =>
  import("./components/SemanticMapView").then((m) => ({ default: m.SemanticMapView })),
);
const GalleryView = lazy(() =>
  import("./components/GalleryView").then((m) => ({ default: m.GalleryView })),
);
const TimelineView = lazy(() =>
  import("./components/TimelineView").then((m) => ({ default: m.TimelineView })),
);
const KanbanView = lazy(() =>
  import("./components/KanbanView").then((m) => ({ default: m.KanbanView })),
);
const DashboardView = lazy(() =>
  import("./components/DashboardView").then((m) => ({ default: m.DashboardView })),
);

export function App() {
  const [searchOpen, setSearchOpen] = useState(false);
  // The agent panel is a panel rather than a route, so its state sits here beside the
  // search palette's: both overlay whatever screen the reader is on.
  const [agentOpen, setAgentOpen] = useState(false);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setSearchOpen((open) => !open);
        return;
      }
      if (isAgentPanelKey(e)) {
        e.preventDefault();
        setAgentOpen((open) => !open);
        return;
      }
      // ⌘\ / Ctrl+\ pulls focus into the documents tree
      if (isTreeFocusKey(e)) {
        e.preventDefault();
        requestTreeFocus();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  useEffect(() => connectLiveUpdates(() => applyLiveChange()), []);

  // publish the stored reading preferences on the root before the first
  // document paints, so a reload keeps its text size and measure
  useEffect(() => {
    applyReadingPrefs(currentReadingPrefs());
  }, []);

  return (
    <ThemeProvider>
      <OpenDocsProvider>
        <div className="app-shell">
          <TopBar onOpenSearch={() => setSearchOpen(true)} onOpenAgent={() => setAgentOpen(true)} />
          <Routes>
            <Route path="/" element={<Navigate to="/dashboard" replace />} />
            <Route path="/dashboard" element={<DashboardRoute />} />
            <Route path="/agent/delegation" element={<DelegationPage />} />
            <Route path="/knowledge/learn/course/*" element={<LearnPage mode="course" />} />
            <Route path="/knowledge/learn/lesson/*" element={<LearnPage mode="lesson" />} />
            <Route path="/project/docs" element={<DocumentsPage />} />
            <Route path="/project/docs/*" element={<DocumentsPage />} />
            <Route path="/knowledge/docs" element={<DocumentsPage />} />
            <Route path="/knowledge/docs/*" element={<DocumentsPage />} />
            <Route path="/project/map" element={<MapRoute />} />
            <Route path="/project/gallery" element={<GalleryRoute />} />
            <Route path="/project/timeline" element={<TimelineRoute />} />
            <Route path="/project/kanban" element={<KanbanRoute />} />
            <Route path="/knowledge/wiki" element={<WikiPage />}>
              <Route index element={<Navigate to="/knowledge/wiki/graph" replace />} />
              <Route path="graph" element={<GraphRoute />} />
              <Route path="board/*" element={<WikiBoardView />} />
              <Route path="*" element={<WikiPageDetail />} />
            </Route>
            {/* Keep old bookmarks working while section pages move under their owners. */}
            <Route path="/delegation" element={<LegacyRouteRedirect to="/agent/delegation" />} />
            <Route path="/wiki" element={<LegacyRouteRedirect toPrefix="/knowledge/wiki" />} />
            <Route path="/wiki/*" element={<LegacyRouteRedirect toPrefix="/knowledge/wiki" />} />
            <Route path="/learn/*" element={<LegacyRouteRedirect toPrefix="/knowledge/learn" />} />
            <Route path="/docs" element={<DocumentsPage />} />
            <Route path="/docs/map" element={<LegacyRouteRedirect to="/project/map" />} />
            <Route path="/docs/gallery" element={<LegacyRouteRedirect to="/project/gallery" />} />
            <Route path="/docs/timeline" element={<LegacyRouteRedirect to="/project/timeline" />} />
            <Route path="/docs/kanban" element={<LegacyRouteRedirect to="/project/kanban" />} />
            <Route path="/docs/dashboard" element={<LegacyRouteRedirect to="/dashboard" />} />
            <Route path="/docs/*" element={<DocumentsPage />} />
            <Route path="*" element={<p className="content__empty">not found</p>} />
          </Routes>
          <SearchPalette open={searchOpen} onOpenChange={setSearchOpen} />
          <AgentPanel open={agentOpen} onOpenChange={setAgentOpen} />
        </div>
      </OpenDocsProvider>
    </ThemeProvider>
  );
}

function DashboardRoute() {
  return (
    <Suspense fallback={<p className="content__empty">Loading dashboard…</p>}>
      <DashboardView />
    </Suspense>
  );
}

function MapRoute() {
  return (
    <Suspense fallback={<p className="content__empty">Loading map…</p>}>
      <SemanticMapView />
    </Suspense>
  );
}

function GalleryRoute() {
  return (
    <Suspense fallback={<p className="content__empty">Loading gallery…</p>}>
      <GalleryView />
    </Suspense>
  );
}

function TimelineRoute() {
  return (
    <Suspense fallback={<p className="content__empty">Loading timeline…</p>}>
      <TimelineView />
    </Suspense>
  );
}

function KanbanRoute() {
  return (
    <Suspense fallback={<p className="content__empty">Loading kanban…</p>}>
      <KanbanView />
    </Suspense>
  );
}

function GraphRoute() {
  return (
    <Suspense fallback={<p className="content__empty">Loading graph…</p>}>
      <WikiGraphView />
    </Suspense>
  );
}

function LegacyRouteRedirect({ to, toPrefix }: { to?: string; toPrefix?: string }) {
  const { pathname, search, hash } = useLocation();
  const navigate = useNavigate();
  useEffect(() => {
    const target = to ?? `${toPrefix}${pathname.replace(/^\/(wiki|learn)\/?/, "/")}`;
    navigate(`${target}${search}${hash}`, { replace: true });
  }, [hash, navigate, pathname, search, to, toPrefix]);
  return null;
}
