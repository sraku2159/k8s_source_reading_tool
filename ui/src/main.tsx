import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { ApiProvider } from "./api/ApiProvider";
import { createApiTransport } from "./api/client";
import { routes } from "./routes";
import { toRouteObjects } from "./routing";
import { UiProvider } from "./ui/UiProvider";

const router = createBrowserRouter(toRouteObjects(routes));
const transport = createApiTransport();

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing in index.html");
}
createRoot(root).render(
  <StrictMode>
    <UiProvider>
      <ApiProvider transport={transport}>
        <RouterProvider router={router} />
      </ApiProvider>
    </UiProvider>
  </StrictMode>,
);
