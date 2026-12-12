import { useCallback, useEffect, useMemo, useReducer, useRef, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { fetchTree } from "../lib/api";
import { CONTEXT_PATHS } from "../lib/contextPaths";
import {
  documentPathAtRoute,
  documentRootRoute,
  documentRoute,
  documentScopeAtPath,
} from "../lib/documentRoutes";
import { initialOpenDocs, loadOpenDocs, openDocsReducer, saveOpenDocs } from "../lib/openDocs";
import { OpenDocsContext, type OpenDocsApi } from "../lib/openDocsContext";

/** Legacy route prefix retained for existing deep links. */
const DOCS_PREFIX = "/docs/";

/** Old standalone view routes redirect elsewhere; they are not document paths. */
const LEGACY_VIEW_PATHS = new Set([
  "/docs/map",
  "/docs/gallery",
  "/docs/timeline",
  "/docs/kanban",
  "/docs/dashboard",
]);

/**
 * App-level open-documents stack: survives wiki ↔ documents navigation so the
 * wiki graph/board can open a document as a documents tab, and persists across
 * reloads through versioned localStorage.
 */
export function OpenDocsProvider({ children }: { children: ReactNode }) {
  const [state, dispatch] = useReducer(openDocsReducer, undefined, initOpenDocs);
  const navigate = useNavigate();
  const location = useLocation();
  // react-router commits a navigation in a transition, so the route change lands
  // after the urgent open-docs state change (and after the dockview activation
  // listener has already fired). This ref is an optimistic mirror of where we
  // have asked to go, so that listener can tell an activation echo from a real
  // navigation; the effect resyncs it to the committed route afterwards.
  const locationRef = useRef(location);
  useEffect(() => {
    locationRef.current = location;
  }, [location]);

  // route → state: an unknown docs path replaces the stack, a known one activates
  useEffect(() => {
    const scopedPath = documentPathAtRoute(location.pathname);
    if (scopedPath !== null) {
      if (scopedPath) dispatch({ type: "route", path: scopedPath });
      return;
    }
    if (!location.pathname.startsWith(DOCS_PREFIX)) return;
    // Old standalone views redirect to their owning section and are not documents.
    if (LEGACY_VIEW_PATHS.has(location.pathname)) return;
    const legacyPath = location.pathname.slice(DOCS_PREFIX.length);
    if (!legacyPath) return;
    const path = legacyPath.startsWith(`${CONTEXT_PATHS.root}/`)
      ? legacyPath
      : `${CONTEXT_PATHS.root}/${legacyPath}`;
    dispatch({ type: "route", path });
    const route = documentRoute(path);
    navigate(`${route}${location.search}${location.hash}`, { replace: true });
  }, [location.hash, location.pathname, location.search, navigate]);

  // state → storage
  useEffect(() => {
    saveOpenDocs(state);
  }, [state]);

  // drop restored tabs whose files disappeared from the corpus
  useEffect(() => {
    let alive = true;
    fetchTree()
      .then((res) => {
        const paths = (res.entries ?? []).map((e) => e.path);
        // an empty listing means "no corpus / tree unavailable", not "delete all"
        if (alive && paths.length > 0) dispatch({ type: "prune", paths });
      })
      .catch(() => {
        // tree unavailable: keep the restored stack as-is
      });
    return () => {
      alive = false;
    };
  }, []);

  const open = useCallback(
    (path: string, hash = "") => {
      dispatch({ type: "open", path });
      const route = documentRoute(path);
      // mark the destination before navigating: the dockview activation echo
      // fires first and must see that we are already heading here
      locationRef.current = {
        ...locationRef.current,
        pathname: route,
        search: "",
        hash,
      };
      navigate(`${route}${hash}`);
    },
    [navigate],
  );

  const activate = useCallback(
    (path: string) => {
      dispatch({ type: "activate", path });
      const route = documentRoute(path);
      if (locationRef.current.pathname === route && locationRef.current.search === "") return;
      locationRef.current = {
        ...locationRef.current,
        pathname: route,
        search: "",
        hash: "",
      };
      navigate(route);
    },
    [navigate],
  );

  const close = useCallback(
    (path: string) => {
      const index = state.docs.indexOf(path);
      const remaining = state.docs.filter((p) => p !== path);
      const wasActive = state.active === path;
      const next = wasActive ? (remaining[index - 1] ?? remaining[index] ?? null) : state.active;
      dispatch({ type: "close", path });
      if (wasActive)
        navigate(
          next
            ? documentRoute(next)
            : documentRootRoute(documentScopeAtPath(locationRef.current.pathname) ?? "project"),
        );
    },
    [state, navigate],
  );

  const closeAll = useCallback(() => {
    dispatch({ type: "closeAll" });
    navigate(documentRootRoute(documentScopeAtPath(locationRef.current.pathname) ?? "project"));
  }, [navigate]);

  // Cmd/Ctrl+W closes the active document unless focus is in a form control
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "w") return;
      const target = e.target as HTMLElement | null;
      const tag = target?.tagName?.toLowerCase();
      if (tag === "input" || tag === "textarea" || tag === "select" || target?.isContentEditable) {
        return;
      }
      if (!state.active) return;
      e.preventDefault();
      close(state.active);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [state.active, close]);

  const api = useMemo<OpenDocsApi>(
    () => ({ state, open, activate, close, closeAll }),
    [state, open, activate, close, closeAll],
  );

  return <OpenDocsContext.Provider value={api}>{children}</OpenDocsContext.Provider>;
}

/** Hydrate the reducer from persisted tabs, falling back to the empty state. */
function initOpenDocs(): typeof initialOpenDocs {
  return loadOpenDocs() ?? initialOpenDocs;
}
