import React from 'react';
import ReactDOM from 'react-dom/client';
import { RouterProvider } from 'react-router-dom';
import { QueryClientProvider } from '@tanstack/react-query';
import { ReactQueryDevtools } from '@tanstack/react-query-devtools';
import { router } from './app/router';
import { AuthProvider } from '@/features/auth/AuthProvider';
import { WSProvider } from '@/features/websocket/WSProvider';
import { PresenceProvider } from '@/features/presence/usePresence';
import { Toaster } from '@/shared/components/ui/toaster';
import { OfflineBanner } from '@/shared/components/OfflineBanner';
import { BrandingSync } from '@/features/branding/useBranding';
import { queryClient } from '@/shared/api/queryClient';
import { registerServiceWorker } from './sw/register';
import { watchInstall } from '@/features/install/install';
import { guardFileDrops } from '@/features/files/fileDrop';
import './styles/globals.css';

registerServiceWorker();
watchInstall();
// A file let go anywhere that does not take one stays out of the way, rather than the browser leaving the app to open it.
guardFileDrops();

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      <AuthProvider>
        <WSProvider>
          <PresenceProvider>
          <BrandingSync />
          <OfflineBanner />
          {/* Until the first loaders answer, the router draws each route's
              hydrateFallbackElement (app/router.tsx).
              useTransitions={false}: a page change is applied at once, as in
              React Router 6. As a transition it waits behind urgent updates, and
              a call page has those all the time (levels, tiles), so leaving a
              call for its conversation never finished. */}
          <RouterProvider router={router} useTransitions={false} />
          <Toaster />
          </PresenceProvider>
        </WSProvider>
      </AuthProvider>
      <ReactQueryDevtools initialIsOpen={false} />
    </QueryClientProvider>
  </React.StrictMode>
);
