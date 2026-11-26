import { Navigate, useParams } from "react-router-dom";
import { documentRoute } from "../lib/documentRoutes";

/**
 * `/knowledge/wiki/<id>` route: the wiki keeps only graph/board, so a wiki page
 * opens as a documents tab instead.
 */
export function WikiPageDetail() {
  const id = useParams()["*"] ?? "";
  return <Navigate to={documentRoute(`context/wiki/${id}.md`, "knowledge")} replace />;
}
