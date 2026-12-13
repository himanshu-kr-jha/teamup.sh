import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { apiErrorMessage, apiFieldErrors } from "@/shared/api/errors";

/**
 * What a form shares with its fields: the sentence the server gave for each
 * field, a way to clear one as soon as the person edits it, and a way for a
 * field to say it is on the form, so the form knows which messages found a home.
 */
export interface FieldErrorsApi {
  errors: Record<string, string>;
  clear: (name: string) => void;
  register: (name: string) => () => void;
}

const FieldErrorsContext = createContext<FieldErrorsApi | null>(null);

export function FieldErrorsProvider({
  api,
  children,
}: {
  api: FieldErrorsApi;
  children: ReactNode;
}) {
  return (
    <FieldErrorsContext.Provider value={api}>
      {children}
    </FieldErrorsContext.Provider>
  );
}

/** The form's field errors, or null for a field used outside any form that keeps them. */
export function useFieldErrorsContext(): FieldErrorsApi | null {
  return useContext(FieldErrorsContext);
}

/**
 * Keeps what the server said about each field of a form, for forms that are
 * and are not dialogs. After a failed request, `apply(err, fallback)` stores the
 * messages tied to a field and returns the words for the form-level banner: only
 * what no field on the form claimed, or the whole message when the failure is
 * not about fields at all (a server error, a lost connection). An empty string
 * means every message found its field and no banner is wanted.
 */
export function useFieldErrors() {
  const [errors, setErrors] = useState<Record<string, string>>({});
  const names = useRef(new Map<string, number>());

  const register = useCallback((name: string) => {
    names.current.set(name, (names.current.get(name) ?? 0) + 1);
    return () => {
      const left = (names.current.get(name) ?? 1) - 1;
      if (left <= 0) names.current.delete(name);
      else names.current.set(name, left);
    };
  }, []);

  const clear = useCallback((name: string) => {
    setErrors((prev) => {
      if (!(name in prev)) return prev;
      const { [name]: _gone, ...rest } = prev;
      return rest;
    });
  }, []);

  const reset = useCallback(() => setErrors({}), []);

  const apply = useCallback((err: unknown, fallback: string): string => {
    const fields = apiFieldErrors(err);
    setErrors(fields);
    const entries = Object.entries(fields);
    if (entries.length === 0) return apiErrorMessage(err, fallback);
    const unclaimed = entries
      .filter(([name]) => !names.current.has(name))
      .map(([, message]) => message);
    return unclaimed.join(" ");
  }, []);

  const api = useMemo<FieldErrorsApi>(
    () => ({ errors, clear, register }),
    [errors, clear, register],
  );
  return { api, errors, apply, reset, clear };
}
