import { useCallback, useMemo } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useAuth } from '@/features/auth/AuthProvider';
import { MAX_PROJECTS, NO_PROJECT, rememberProjects, rememberedProjects } from '../boardState';
import type { TabId } from './logic';

/**
 * The reports' state lives in the address, so a reload, a deep link or the
 * way back from a task lands on the same view. The project filter is also
 * kept on this device, shared with the board.
 */
export function useTabParams() {
  const [params, setParams] = useSearchParams();
  const { user } = useAuth();

  const update = useCallback(
    (changes: Record<string, string | null>) => {
      setParams((current) => {
        const next = new URLSearchParams(current);
        Object.entries(changes).forEach(([key, value]) => {
          if (value) next.set(key, value);
          else next.delete(key);
        });
        return next;
      });
    },
    [setParams]
  );

  const team = params.get('team') ?? undefined;
  const rawProjects = params.get('projects');
  const projectsKey = rawProjects ?? rememberedProjects(user?.id).join(',');
  const projects = useMemo(
    () =>
      [...new Set(projectsKey.split(',').map((k) => k.trim()).filter(Boolean).map((k) => (k.toLowerCase() === NO_PROJECT ? NO_PROJECT : k.toUpperCase())))].slice(
        0,
        MAX_PROJECTS
      ),
    [projectsKey]
  );

  const setProjects = useCallback(
    (keys: string[]) => {
      rememberProjects(user?.id, keys);
      // Written even when empty, so an empty choice wins over what the device remembers.
      setParams((current) => {
        const next = new URLSearchParams(current);
        next.set('projects', keys.join(','));
        return next;
      });
    },
    [setParams, user?.id]
  );

  /** A search string for a link within the reports. The team and project filters carry across tabs. */
  const linkTo = useCallback(
    (tab: TabId, extra: Record<string, string> = {}) => {
      const next = new URLSearchParams({ tab, ...extra });
      if (team) next.set('team', team);
      if (rawProjects !== null) next.set('projects', rawProjects);
      return `?${next.toString()}`;
    },
    [team, rawProjects]
  );

  return {
    tab: params.get('tab'),
    team,
    projects,
    setProjects,
    person: params.get('person'),
    scrum: params.get('scrum'),
    from: params.get('from'),
    to: params.get('to'),
    update,
    linkTo,
    selectTab: useCallback(
      (tab: string) => update({ tab, person: null, scrum: null, from: null, to: null }),
      [update]
    ),
  };
}
