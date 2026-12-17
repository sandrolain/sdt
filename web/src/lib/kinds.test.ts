import { describe, expect, it } from "vitest";
import type { TreeEntry } from "./api";
import {
  availableKinds,
  DOCUMENT_KINDS_BY_SCOPE,
  entryKind,
  entryScope,
  KIND_ORDER,
  kindFromPath,
  kindLabel,
} from "./kinds";

function entry(patch: Partial<TreeEntry>): TreeEntry {
  return { path: "context/x/a.md", ...patch };
}

describe("entryKind", () => {
  it("uses known frontmatter kinds", () => {
    expect(entryKind(entry({ kind: "analysis" }))).toBe("analysis");
    expect(entryKind(entry({ kind: "wiki" }))).toBe("wiki");
  });

  it("maps unknown/empty kinds to other", () => {
    expect(entryKind(entry({ kind: "nope" }))).toBe("other");
    expect(entryKind(entry({}))).toBe("other");
  });

  it("treats canvas entries as canvas regardless of kind", () => {
    expect(entryKind(entry({ canvas: true, kind: "wiki" }))).toBe("canvas");
  });

  it("uses proposal and research kinds", () => {
    expect(entryKind(entry({ kind: "proposal" }))).toBe("proposal");
    expect(entryKind(entry({ kind: "research" }))).toBe("research");
  });

  it("uses the decision kind for decision records", () => {
    expect(entryKind(entry({ kind: "decision" }))).toBe("decision");
  });

  it("uses the instructions kind for the per-type contract modules", () => {
    expect(entryKind(entry({ kind: "instructions" }))).toBe("instructions");
  });

  it("uses the assessment kind for an item bank", () => {
    expect(entryKind(entry({ kind: "assessment" }))).toBe("assessment");
  });

  it("uses the synthesized material kind for a study artefact", () => {
    expect(entryKind(entry({ kind: "material" }))).toBe("material");
  });

  it("uses the theme and syllabus kinds for the two levels above the lesson", () => {
    expect(entryKind(entry({ kind: "theme" }))).toBe("theme");
    expect(entryKind(entry({ kind: "syllabus" }))).toBe("syllabus");
  });

  it("treats mermaid entries as their own kind", () => {
    expect(entryKind(entry({ mermaid: true, kind: "mermaid" }))).toBe("mermaid");
    expect(entryKind(entry({ mermaid: true }))).toBe("mermaid");
  });
});

describe("entryScope", () => {
  it("assigns the declared folders to their document sections", () => {
    expect(DOCUMENT_KINDS_BY_SCOPE.project).toEqual(
      expect.arrayContaining([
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
      ]),
    );
    expect(DOCUMENT_KINDS_BY_SCOPE.knowledge).toEqual(
      expect.arrayContaining([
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
      ]),
    );
    expect(DOCUMENT_KINDS_BY_SCOPE.project).not.toContain("wiki");
    expect(DOCUMENT_KINDS_BY_SCOPE.project).not.toContain("teaching");
    expect(DOCUMENT_KINDS_BY_SCOPE.knowledge).not.toContain("analysis");
  });

  it("classifies every entry into exactly one of Project or Knowledge", () => {
    const entries = [
      entry({ path: "context/wiki/a.md", kind: "wiki" }),
      entry({ path: "context/learning/a.md", kind: "lesson" }),
      entry({ path: "context/teaching/architecture/a.md", kind: "teaching" }),
      entry({ path: "context/research/a.md", kind: "research" }),
      entry({ path: "context/analysis/a.md", kind: "analysis" }),
      entry({ path: "context/wiki/a.canvas", canvas: true }),
      entry({ path: "context/diagrams/a.mmd", mermaid: true }),
      entry({ path: "context/unknown/a.bin" }),
    ];
    const memberships = entries.map((item) =>
      ["project", "knowledge"].filter((s) => entryScope(item) === s),
    );
    expect(memberships.every((scopes) => scopes.length === 1)).toBe(true);
    expect(entries.map(entryScope)).toEqual([
      "knowledge",
      "knowledge",
      "knowledge",
      "knowledge",
      "project",
      "knowledge",
      "project",
      "project",
    ]);
  });
});

describe("kindFromPath", () => {
  it("maps corpus folders to kinds, including plurals", () => {
    expect(kindFromPath("context/instructions/analysis.md")).toBe("instructions");
    expect(kindFromPath("context/proposals/p.md")).toBe("proposal");
    expect(kindFromPath("context/questions/q.md")).toBe("questions");
    expect(kindFromPath("context/research/r.md")).toBe("research");
    expect(kindFromPath("context/wiki/a.md")).toBe("wiki");
    expect(kindFromPath("context/unknown/x.md")).toBe("other");
  });

  it("maps .mmd paths to the mermaid kind", () => {
    expect(kindFromPath("context/wiki/flow.mmd")).toBe("mermaid");
  });

  it("tells an assessment from the lesson it shares a folder with", () => {
    expect(kindFromPath("context/learning/architecture/four-key-metrics.assessment.md")).toBe(
      "assessment",
    );
    expect(kindFromPath("context/learning/architecture/four-key-metrics.md")).toBe("lesson");
  });

  it("tells the two course levels from the lessons and from each other", () => {
    expect(kindFromPath("context/learning/themes/delivery-metrics.theme.md")).toBe("theme");
    expect(kindFromPath("context/learning/syllabi/software-architect.syllabus.md")).toBe(
      "syllabus",
    );
    expect(kindFromPath("context/learning/architecture/four-key-metrics.md")).toBe("lesson");
  });
});

describe("kindLabel", () => {
  it("labels kinds with human plurals", () => {
    expect(kindLabel("analysis")).toBe("Analyses");
    expect(kindLabel("notes")).toBe("Notes");
    expect(kindLabel("source")).toBe("Sources");
    expect(kindLabel("instructions")).toBe("Instructions");
    expect(kindLabel("plan")).toBe("Plans");
    expect(kindLabel("material")).toBe("Materials");
    expect(kindLabel("worklog")).toBe("Work log");
    expect(kindLabel("decision")).toBe("Decisions");
    expect(kindLabel("mermaid")).toBe("Diagrams");
    expect(kindLabel("other")).toBe("Other");
  });

  it("has a label for every kind", () => {
    for (const kind of KIND_ORDER) {
      expect(kindLabel(kind)).toBeTruthy();
    }
  });
});

describe("availableKinds", () => {
  it("lists entries in corpus order with canvas appended", () => {
    const kinds = availableKinds([
      entry({ kind: "worklog" }),
      entry({ kind: "analysis" }),
      entry({ canvas: true }),
      entry({ kind: "wiki" }),
      entry({ kind: "nope" }),
    ]);
    expect(kinds.indexOf("analysis")).toBeLessThan(kinds.indexOf("worklog"));
    expect(kinds[kinds.length - 1]).toBe("canvas");
    expect(kinds).toContain("other");
  });

  it("orders proposal before research", () => {
    const kinds = availableKinds([entry({ kind: "research" }), entry({ kind: "proposal" })]);
    expect(kinds.indexOf("proposal")).toBeLessThan(kinds.indexOf("research"));
  });
});
