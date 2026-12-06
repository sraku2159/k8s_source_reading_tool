import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { routes } from "./routes";
import { toRouteObjects } from "./routing";

const router = createBrowserRouter(toRouteObjects(routes));

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing in index.html");
}
createRoot(root).render(
  <StrictMode>
    <RouterProvider router={router} />
  </StrictMode>,
);
