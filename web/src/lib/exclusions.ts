/** Corpus paths excluded from tree/viewer/search (mirrors internal/corpus).
 *  instructions/ is corpus content; .tmp/.trash/scripts/.refs/sdtdocs stay out. */
const EXCLUDED_DIRS = new Set([".tmp", "tmp", ".trash", "trash", "scripts", ".refs", "refs", "sdtdocs"]);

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
