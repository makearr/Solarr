import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";

import { queryClient } from "./api/queryClient";
import { App } from "./app/App";
import { ErrorBoundary } from "./app/ErrorBoundary";
import { reportUncaughtErrors } from "./lib/reportError";
import "./index.css";

const container = document.getElementById("root");
if (!container) throw new Error("index.html is missing #root");

reportUncaughtErrors();

createRoot(container).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ErrorBoundary name="Solarr">
        <App />
      </ErrorBoundary>
    </QueryClientProvider>
  </StrictMode>,
);
