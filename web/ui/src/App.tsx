import { BrowserRouter, Navigate, Routes, Route } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Toaster } from "sonner";
import "./index.css";

import { ConfirmProvider } from "@beacon-shared/ConfirmDialog";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import Shell from "@/layouts/Shell";
import SignInPage from "@/pages/signin/SignInPage";
import HomePage from "@/pages/home/HomePage";
import TitlePage from "@/pages/title/TitlePage";
import RequestsPage from "@/pages/requests/RequestsPage";
import PeoplePage from "@/pages/people/PeoplePage";
import SystemPage from "@/pages/settings/system/SystemPage";
import LogsPage from "@/pages/settings/system/Logs";

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } },
});

export default function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <ConfirmProvider>
        <BrowserRouter>
          <ErrorBoundary>
            <Routes>
              <Route path="signin" element={<SignInPage />} />
              <Route element={<Shell />}>
                <Route index element={<HomePage />} />
                <Route path="movie/:tmdbId" element={<TitlePage kind="movie" />} />
                <Route path="show/:tmdbId" element={<TitlePage kind="show" />} />
                <Route path="requests" element={<RequestsPage />} />
                <Route path="people" element={<PeoplePage />} />
                <Route path="system" element={<SystemPage />} />
                <Route path="logs" element={<LogsPage />} />
                <Route path="*" element={<Navigate to="/" replace />} />
              </Route>
            </Routes>
          </ErrorBoundary>
        </BrowserRouter>
      </ConfirmProvider>
      <Toaster
        theme="dark"
        position="bottom-right"
        expand
        toastOptions={{
          style: {
            background: "var(--color-bg-elevated)",
            border: "1px solid var(--color-border-default)",
            color: "var(--color-text-primary)",
          },
        }}
      />
    </QueryClientProvider>
  );
}
