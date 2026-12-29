import { useQuery } from '@tanstack/react-query';
import { projectsApi } from '@/shared/api/client';
import { knownProjects, projectIds } from '../boardState';
import { useTabParams } from './useTabParams';

/**
 * The reports' project filter: the keys in the address (or remembered on this
 * device), the ids the server takes, and whether they are known yet. Keys of
 * projects that are gone are dropped quietly.
 */
export function useReportProjects() {
  const { projects: asked, setProjects } = useTabParams();
  const { data, isPending } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list() });
  const projects = data?.data ?? [];
  const keys = isPending ? asked : knownProjects(asked, projects);
  return {
    keys,
    ids: projectIds(keys, projects),
    ready: asked.length === 0 || !isPending,
    projects,
    setProjects,
  };
}
