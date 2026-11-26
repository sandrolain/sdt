import { describe, expect, it } from "vitest";
import {
  documentPathAtRoute,
  documentRootRoute,
  documentRoute,
  documentScopeAtPath,
} from "./documentRoutes";

describe("document routes", () => {
  it("uses a dedicated route for each document context", () => {
    expect(documentRootRoute("project")).toBe("/project/docs");
    expect(documentRootRoute("knowledge")).toBe("/knowledge/docs");
    expect(documentRoute("context/analysis/a.md")).toBe("/project/docs/context/analysis/a.md");
    expect(documentRoute("context/wiki/a.md")).toBe("/knowledge/docs/context/wiki/a.md");
  });

  it("resolves the route context and document path", () => {
    expect(documentScopeAtPath("/knowledge/docs/context/wiki/a.md")).toBe("knowledge");
    expect(documentScopeAtPath("/project/docs/context/analysis/a.md")).toBe("project");
    expect(documentPathAtRoute("/knowledge/docs/context/wiki/a.md")).toBe("context/wiki/a.md");
    expect(documentPathAtRoute("/project/docs")).toBe("");
    expect(documentPathAtRoute("/docs/context/a.md")).toBeNull();
  });
});
