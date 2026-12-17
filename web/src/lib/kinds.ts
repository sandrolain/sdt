import type { TreeEntry } from "./api";
import { CONTEXT_PATHS } from "./contextPaths";

export type EntryKind =
  | "wiki"
  | "lesson"
  | "material"
  | "practice"
  | "teaching"
  | "assessment"
  | "theme"
  | "syllabus"
  | "instructions"
  | "analysis"
  | "notes"
  | "source"
  | "tasks"
  | "plan"
  | "worklog"
  | "decision"
  | "questions"
  | "proposal"
  | "prompt"
  | "research"
  | "architecture"
  | "mermaid"
  | "other";
export type EntryFilterKind = EntryKind | "canvas";
export type DocumentScope = "project" | "knowledge";

/** Kind folders owned by each Documents route; special forms can be path-owned in either lane. */
export const DOCUMENT_KINDS_BY_SCOPE: Record<DocumentScope, readonly EntryFilterKind[]> = {
  project: [
    "instructions",
    "analysis",
    "notes",
    "tasks",
    "plan",
    "worklog",
    "decision",
    "questions",
    "proposal",
    "prompt",
    "architecture",
    "canvas",
    "mermaid",
    "other",
  ],
  knowledge: [
    "wiki",
    "source",
    "research",
    "lesson",
    "material",
    "practice",
    "teaching",
    "assessment",
    "theme",
    "syllabus",
    "canvas",
    "mermaid",
    "other",
  ],
};

const KNOWLEDGE_KINDS = new Set<EntryFilterKind>([
  "wiki",
  "source",
  "research",
  "lesson",
  "material",
  "practice",
  "teaching",
  "assessment",
  "theme",
  "syllabus",
]);

/** Classify each corpus entry into exactly one of the two document workspaces. */
export function entryScope(e: TreeEntry): DocumentScope {
  const kind = entryKind(e);
  if (KNOWLEDGE_KINDS.has(kind)) return "knowledge";
  if (kind === "canvas" || kind === "mermaid" || kind === "other") {
    return e.path.startsWith(`${CONTEXT_PATHS.wiki}/`) ||
      e.path.startsWith(`${CONTEXT_PATHS.learning}/`)
      ? "knowledge"
      : "project";
  }
  return "project";
}

export function scopeForPath(path: string, kind?: string): DocumentScope {
  return entryScope({ path, kind } as TreeEntry);
}

/** Stable, deduped list of visible kinds, in corpus-sensible order. */
export const KIND_ORDER: EntryKind[] = [
  "wiki",
  "lesson",
  "material",
  "practice",
  "teaching",
  "assessment",
  "theme",
  "syllabus",
  "instructions",
  "analysis",
  "notes",
  "source",
  "plan",
  "tasks",
  "worklog",
  "decision",
  "questions",
  "architecture",
  "proposal",
  "prompt",
  "research",
  "mermaid",
  "other",
];

/** Human plural labels for every kind's tree section header. */
const KIND_LABELS: Record<EntryFilterKind, string> = {
  wiki: "Wiki",
  lesson: "Lessons",
  material: "Materials",
  practice: "Practice",
  teaching: "Teaching matter",
  assessment: "Assessments",
  theme: "Themes",
  syllabus: "Syllabi",
  instructions: "Instructions",
  analysis: "Analyses",
  notes: "Notes",
  source: "Sources",
  tasks: "Tasks",
  plan: "Plans",
  worklog: "Work log",
  decision: "Decisions",
  questions: "Questions",
  architecture: "Architecture",
  proposal: "Proposals",
  prompt: "Prompts",
  research: "Research",
  mermaid: "Diagrams",
  other: "Other",
  canvas: "Canvas",
};

/** Map a raw entry to a display kind. Canvas entries are treated as their own kind. */
export function entryKind(e: TreeEntry): EntryFilterKind {
  if (e.canvas) return "canvas";
  if (e.mermaid) return "mermaid";
  const k = e.kind ?? "other";
  return (KIND_ORDER as string[]).includes(k) ? (k as EntryKind) : "other";
}

export function kindLabel(k: EntryFilterKind): string {
  return KIND_LABELS[k] ?? KIND_LABELS.other;
}

/** Material Symbols glyph for a kind folder/entry. */
const KIND_ICONS: Record<EntryFilterKind, string> = {
  wiki: "menu_book",
  lesson: "school",
  material: "auto_stories",
  practice: "library_books",
  teaching: "inventory_2",
  assessment: "fact_check",
  theme: "workspaces",
  syllabus: "route",
  instructions: "rule",
  analysis: "analytics",
  notes: "sticky_note_2",
  source: "bookmark",
  tasks: "checklist",
  plan: "map",
  worklog: "history",
  decision: "gavel",
  questions: "help",
  proposal: "description",
  research: "travel_explore",
  prompt: "terminal",
  architecture: "account_tree",
  other: "description",
  canvas: "dashboard",
  mermaid: "polyline",
};

/** Catppuccin token (CSS var reference) for a kind. */
const KIND_COLORS: Record<EntryFilterKind, string> = {
  wiki: "var(--ctp-blue)",
  lesson: "var(--ctp-teal)",
  material: "var(--ctp-teal)",
  practice: "var(--ctp-teal)",
  teaching: "var(--ctp-teal)",
  assessment: "var(--ctp-teal)",
  theme: "var(--ctp-teal)",
  syllabus: "var(--ctp-sapphire)",
  instructions: "var(--ctp-rosewater)",
  analysis: "var(--ctp-mauve)",
  notes: "var(--ctp-green)",
  source: "var(--ctp-subtext1)",
  tasks: "var(--ctp-yellow)",
  plan: "var(--ctp-peach)",
  worklog: "var(--ctp-overlay1)",
  decision: "var(--ctp-red)",
  questions: "var(--ctp-sky)",
  proposal: "var(--ctp-sapphire)",
  research: "var(--ctp-pink)",
  prompt: "var(--ctp-teal)",
  architecture: "var(--ctp-lavender)",
  other: "var(--ctp-overlay0)",
  canvas: "var(--ctp-teal)",
  mermaid: "var(--ctp-flamingo)",
};

export function kindIcon(k: EntryFilterKind): string {
  return KIND_ICONS[k] ?? KIND_ICONS.other;
}

export function kindColor(k: EntryFilterKind): string {
  return KIND_COLORS[k] ?? KIND_COLORS.other;
}

/** Corpus folder names whose kind name differs (plural or renamed). */
const FOLDER_KINDS: Record<string, EntryKind> = {
  learning: "lesson",
  sources: "source",
  plans: "plan",
  decisions: "decision",
  proposals: "proposal",
  prompts: "prompt",
};

/** Best-effort kind from a corpus path alone (`context/<folder>/…`). */
export function kindFromPath(path: string): EntryFilterKind {
  if (path.endsWith(".mmd")) return "mermaid";
  // An assessment shares the learning folder with the lesson it serves; only the
  // file name tells the two apart, so the suffix decides before the folder does.
  if (path.endsWith(".assessment.md")) return "assessment";
  // A theme and a syllabus live under the learning folder too, in their own
  // directories; the suffix on the file name is what the reader resolves.
  if (path.endsWith(".theme.md")) return "theme";
  if (path.endsWith(".syllabus.md")) return "syllabus";
  const segments = path.split("/").filter(Boolean);
  if (segments.length < 3) return "other";
  const folder = segments[1];
  const kind = FOLDER_KINDS[folder] ?? folder;
  return (KIND_ORDER as string[]).includes(kind) ? (kind as EntryKind) : "other";
}

/** All kinds present in the tree, canvas represented specially, sorted by KIND_ORDER. */
export function availableKinds(entries: TreeEntry[]): EntryFilterKind[] {
  const seen = new Set<EntryFilterKind>();
  for (const e of entries) seen.add(entryKind(e));
  const kinds: EntryFilterKind[] = KIND_ORDER.filter((k) => seen.has(k));
  if (seen.has("canvas")) kinds.push("canvas");
  return kinds;
}
