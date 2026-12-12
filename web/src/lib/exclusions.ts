import { CONTEXT_PATHS } from "./contextPaths";

/** Corpus paths excluded from tree/viewer/search (mirrors internal/corpus). */
const EXCLUDED_DIRS = new Set([
  CONTEXT_PATHS.tmp.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.legacyTmp.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.trash.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.legacyTrash.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.scripts.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.refs.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.legacyRefs.slice(CONTEXT_PATHS.root.length + 1),
  CONTEXT_PATHS.sdtdocs.slice(CONTEXT_PATHS.root.length + 1),
]);

/** Collapse `.`/`..` and normalize separators to a slash-separated relative path. */
export function normalizeCorpusPath(rel: string): string {
  const parts: string[] = [];
  for (const part of rel.replace(/\\/g, "/").split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") parts.pop();
    else parts.push(part);
  }
  return parts.join("/");
}

/** True when a corpus-relative path is excluded (excluded dir segment or a generated corpus file). */
export function isExcludedPath(rel: string): boolean {
  const clean = normalizeCorpusPath(rel);
  if (clean === "context/README.md") return true;
  if (clean === "context/todo.md") return true;
  return clean.split("/").some((seg) => EXCLUDED_DIRS.has(seg));
}
