import type { DocumentScope } from "./kinds";
import { scopeForPath } from "./kinds";

export const DOCUMENT_ROOT: Record<DocumentScope, string> = {
  project: "/project/docs",
  knowledge: "/knowledge/docs",
};

export function documentRoute(path: string, scope = scopeForPath(path), hash = ""): string {
  return `${DOCUMENT_ROOT[scope]}/${path}${hash}`;
}

export function documentRootRoute(scope: DocumentScope): string {
  return DOCUMENT_ROOT[scope];
}

export function documentScopeAtPath(pathname: string): DocumentScope | null {
  if (pathname === "/knowledge/docs" || pathname.startsWith("/knowledge/docs/")) return "knowledge";
  if (pathname === "/project/docs" || pathname.startsWith("/project/docs/")) return "project";
  return null;
}

export function documentPathAtRoute(pathname: string): string | null {
  const scope = documentScopeAtPath(pathname);
  if (!scope) return null;
  const prefix = `${DOCUMENT_ROOT[scope]}/`;
  return pathname.startsWith(prefix) ? decodeURIComponent(pathname.slice(prefix.length)) : "";
}
