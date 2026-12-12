import { Navigate, useParams } from "react-router-dom";
import { documentRoute } from "../lib/documentRoutes";
import { CONTEXT_PATHS } from "../lib/contextPaths";

/**
 * `/knowledge/wiki/<id>` route: the wiki keeps only graph/board, so a wiki page
 * opens as a documents tab instead.
 */
export function WikiPageDetail() {
  const id = useParams()["*"] ?? "";
  return <Navigate to={documentRoute(`${CONTEXT_PATHS.wiki}/${id}.md`, "knowledge")} replace />;
}
