import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Check, CircleDot, Copy, GitBranch, GitCommitHorizontal, X } from 'lucide-react';
import { integrationsApi, projectsApi } from '@/shared/api/client';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { ShowMoreButton, useShowMore } from '@/shared/components/ShowMore';
import { useToast } from '@/shared/hooks/useToast';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { PR_STATE, branchFor } from '../development';
import { liveTaskQuery } from '../liveQuery';
import { StartDevelopment, TaskBranches } from '../StartDevelopment';
import { AddLink } from './parts';
import type { TaskDetail } from './useTask';

const REVIEW: Record<string, string> = {
  requested: 'review requested',
  approved: 'approved',
  changes_requested: 'asked for changes',
  commented: 'commented',
};

/** What the Development row needs: the code that names the task, and the project's repositories. */
export function useDevelopment(task: Pick<TaskDetail, 'id' | 'key' | 'title' | 'projectId'>) {
  const { data } = useQuery({
    queryKey: ['task-code', task.id],
    queryFn: () => integrationsApi.taskCode(task.id).then((r) => r.data),
    ...liveTaskQuery,
  });
  const { data: projectsData } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list(), enabled: !!task.projectId });
  const project = task.projectId ? projectsData?.data.find((p) => p.id === task.projectId) : undefined;
  const hasRepos = (project?.repositories.length ?? 0) > 0;
  const prs = data?.pullRequests ?? [];
  const commits = data?.commits ?? [];
  const branches = data?.branches ?? [];
  // A repository that has the task's branch already is not offered again.
  const started = new Set(branches.map((b) => b.repository));
  const unstarted = project?.repositories.filter((r) => !started.has(r.fullName)) ?? [];
  // Only a task whose project has repositories is about code; anywhere else
  // the row shows only once some code has named the task anyway.
  const show = !!task.key && (hasRepos || prs.length > 0 || commits.length > 0 || branches.length > 0);
  return { show, project, hasRepos, prs, commits, branches, unstarted };
}

type Development = ReturnType<typeof useDevelopment>;

/**
 * The work done for a task in GitHub or Bitbucket, compact: its pull requests
 * and branches, how many commits, and Start development behind one link, so
 * a task with a pull request open is not asked to start again.
 */
export function DevelopmentValue({ task, data }: { task: TaskDetail; data: Development }) {
  const { project, hasRepos, prs, commits, branches, unstarted } = data;
  const [starting, setStarting] = useState(false);
  const morePrs = useShowMore(prs, 3);
  const moreCommits = useShowMore(commits, 3);
  const key = task.key!;
  const branch = branchFor(key, task.title);
  const canStart = !!project && unstarted.length > 0;

  return (
    <div className="min-w-0 space-y-2 py-1 text-sm">
      {prs.length > 0 && (
        <div>
          <ul className="space-y-1.5" aria-label="Pull requests">
            {morePrs.visible.map((pr) => {
              const state = PR_STATE[pr.state];
              const Icon = state.icon;
              return (
                <li key={pr.id} className="min-w-0">
                  <a href={pr.url} target="_blank" rel="noopener noreferrer" className="group/pr flex items-start gap-1.5" title={`${pr.repository}#${pr.number}`}>
                    <span className={cn('mt-[3px] inline-flex shrink-0 items-center gap-0.5 rounded-full px-1.5 py-px text-[11px] font-medium', state.tone)}>
                      <Icon className="h-3 w-3" aria-hidden="true" />
                      {state.label}
                    </span>
                    <span className="line-clamp-2 min-w-0 break-anywhere font-medium group-hover/pr:underline">{pr.title}</span>
                  </a>
                  <p className="flex flex-wrap items-center gap-x-1.5 pl-0.5 text-xs text-muted-foreground">
                    <span className="truncate">#{pr.number}</span>
                    <span aria-hidden="true">·</span>
                    <span className="truncate">{pr.author.name || `@${pr.author.login}`}</span>
                    {pr.checks === 'failing' && (
                      <span className="inline-flex items-center gap-0.5 text-red-600">
                        <X className="h-3 w-3" aria-hidden="true" />
                        checks failing
                      </span>
                    )}
                    {pr.checks === 'passing' && (
                      <span className="inline-flex items-center gap-0.5 text-emerald-600">
                        <Check className="h-3 w-3" aria-hidden="true" />
                        checks passing
                      </span>
                    )}
                  </p>
                  {pr.reviewers.length > 0 && (
                    <ul className="space-y-0.5 pl-0.5 pt-0.5 text-xs" aria-label="Reviewers">
                      {pr.reviewers.map((r) => (
                        <li key={r.login} className="flex min-w-0 items-center gap-1.5">
                          {r.state === 'approved' ? (
                            <Check className="h-3 w-3 shrink-0 text-emerald-600" aria-hidden="true" />
                          ) : r.state === 'changes_requested' ? (
                            <X className="h-3 w-3 shrink-0 text-red-600" aria-hidden="true" />
                          ) : (
                            <CircleDot className="h-3 w-3 shrink-0 text-amber-500" aria-hidden="true" />
                          )}
                          <span className="truncate">{r.name || `@${r.login}`}</span>
                          <span className="shrink-0 text-muted-foreground">{REVIEW[r.state] ?? r.state}</span>
                        </li>
                      ))}
                    </ul>
                  )}
                </li>
              );
            })}
          </ul>
          <div className="-ml-2">
            <ShowMoreButton state={morePrs} noun={['pull request', 'pull requests']} />
          </div>
        </div>
      )}

      <TaskBranches branches={branches} />

      {hasRepos && branches.length === 0 && <BranchName branch={branch} taskKey={key} />}

      {commits.length > 0 && (
        <div>
          <ul className="space-y-1" aria-label="Commits">
            {moreCommits.visible.map((c) => (
              <li key={c.sha} className="flex items-start gap-1.5 text-xs">
                <GitCommitHorizontal className="mt-px h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <a href={c.url} target="_blank" rel="noopener noreferrer" className="min-w-0 flex-1 truncate hover:underline" title={c.message}>
                  {c.message.split('\n')[0]}
                </a>
                <span className="shrink-0 text-muted-foreground">{formatRelativeTime(c.committedAt)}</span>
              </li>
            ))}
          </ul>
          <div className="-ml-2">
            <ShowMoreButton state={moreCommits} noun={['commit', 'commits']} />
          </div>
        </div>
      )}

      {canStart && (
        <>
          <AddLink onClick={() => setStarting(true)}>{branches.length > 0 ? 'Start on another repository' : 'Start development'}</AddLink>
          <Dialog open={starting} onOpenChange={setStarting}>
            <DialogContent className="max-w-lg">
              <DialogHeader>
                <DialogTitle>Start development</DialogTitle>
                <DialogDescription>
                  TeamUp makes the branch for {key} on one of {project.name}&apos;s repositories. Or put{' '}
                  <span className="font-mono">{key}</span> in a pull request&apos;s title or a commit message.
                </DialogDescription>
              </DialogHeader>
              <StartDevelopment
                again={branches.length > 0}
                taskId={task.id}
                taskKey={key}
                branch={branch}
                projectId={project.id}
                projectName={project.name}
                repos={unstarted}
              />
            </DialogContent>
          </Dialog>
        </>
      )}
    </div>
  );
}

/** The branch name that links work to this task, to copy. */
function BranchName({ branch, taskKey }: { branch: string; taskKey: string }) {
  const toast = useToast();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(branch);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      toast.error('Could not copy. Select the name and copy it instead.');
    }
  };
  return (
    <div className="space-y-0.5">
      <div className="flex items-center gap-1 rounded-md border border-border bg-muted/40 py-0.5 pl-2 pr-0.5" title={`Or put ${taskKey} in a pull request's title or a commit message.`}>
        <GitBranch className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
        <code className="min-w-0 flex-1 truncate text-xs">{branch}</code>
        <button
          type="button"
          onClick={copy}
          aria-label="Copy branch name"
          className="flex h-6 w-6 shrink-0 items-center justify-center rounded text-muted-foreground hover:bg-accent hover:text-foreground"
        >
          {copied ? <Check className="h-3.5 w-3.5 text-emerald-600" aria-hidden="true" /> : <Copy className="h-3.5 w-3.5" aria-hidden="true" />}
        </button>
      </div>
    </div>
  );
}
