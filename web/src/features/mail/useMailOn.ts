import { useAuthStore } from '@/shared/store/authStore';

/**
 * Whether this server runs TeamUp Mail, as the server told the app with the
 * person (/auth/me). False until it says so, and for good on a server without the
 * mail engine, where nothing about Mail is shown and nothing asks it anything.
 */
export function useMailOn(): boolean {
  return useAuthStore((s) => s.user?.features?.mail === true);
}
