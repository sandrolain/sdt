import { parseFrontmatter } from "./frontmatter";
import { displayTitle, frontmatterTitle } from "./titles";
import { CONTEXT_PATHS } from "./contextPaths";

/** Metadata card shown on link hover. */
export interface PreviewMeta {
  title: string;
  summary: string;
  created: string;
  modified: string;
  /** frontmatter `image` value, unresolved (see `imageUrl`) */
  image: string;
  path: string;
}

/** Session cache of preview metadata, keyed by corpus path. */
const cache = new Map<string, PreviewMeta>();

/** Test-only cache reset. */
export function clearPreviewCache(): void {
  cache.clear();
}

/** Corpus path targeted by a previewable in-document link, or null. */
export function previewPathFromHref(href: string): string | null {
  // a `#fragment` names a section, not a document: the card previews the file
  // the fragment belongs to, so it must not travel into the query
  const [pathname] = href.split(/[?#]/);
  const docsPrefix = pathname.startsWith("/knowledge/docs/")
    ? "/knowledge/docs/"
    : pathname.startsWith("/project/docs/")
      ? "/project/docs/"
      : pathname.startsWith("/docs/")
        ? "/docs/"
        : null;
  if (docsPrefix) {
    const path = pathname.slice(docsPrefix.length);
    return path ? decodeURIComponent(path) : null;
  }
  const wikiPrefix = pathname.startsWith("/knowledge/wiki/")
    ? "/knowledge/wiki/"
    : pathname.startsWith("/wiki/")
      ? "/wiki/"
      : null;
  if (wikiPrefix) {
    const id = pathname.slice(wikiPrefix.length);
    if (!id || id === "graph" || id === "board" || id.startsWith("board/")) return null;
    return `${CONTEXT_PATHS.wiki}/${decodeURIComponent(id)}.md`;
  }
  return null;
}

/** Metadata parsed from a document's frontmatter and path. */
export function previewMeta(path: string, frontmatter?: string): PreviewMeta {
  const fields = parseFrontmatter(frontmatter);
  const value = (key: string) => fields.find((f) => f.key === key)?.values[0] ?? "";
  return {
    title: frontmatterTitle(frontmatter) || displayTitle({ path }),
    summary: value("summary"),
    created: value("created"),
    modified: value("updated"),
    image: value("image"),
    path,
  };
}

/** Fetch + parse a document's preview metadata, cached by path. */
export async function loadPreview(path: string, signal: AbortSignal): Promise<PreviewMeta> {
  const cached = cache.get(path);
  if (cached !== undefined) return cached;
  const res = await fetch(`/api/doc?path=${encodeURIComponent(path)}`, { signal });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const doc = (await res.json()) as { frontmatter?: string; markdown?: string };
  if (signal.aborted) throw new DOMException("aborted", "AbortError");
  const meta = previewMeta(path, doc.frontmatter);
  cache.set(path, meta);
  return meta;
}
