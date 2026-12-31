import { GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft } from 'lucide-react';
import type { CodePullRequest } from '@/shared/api/client';

/** The branch name that links work to this task: pho-12-fix-sign-in. */
export function branchFor(key: string, title: string): string {
  const words = title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .split('-')
    .slice(0, 6)
    .join('-');
  return [key.toLowerCase(), words].filter(Boolean).join('-');
}

/** How a pull request's state is shown: its word, its mark and its colours. */
export const PR_STATE: Record<CodePullRequest['state'], { label: string; icon: typeof GitPullRequest; tone: string }> = {
  open: { label: 'Open', icon: GitPullRequest, tone: 'text-emerald-600 bg-emerald-50 dark:bg-emerald-950/50' },
  draft: { label: 'Draft', icon: GitPullRequestDraft, tone: 'text-muted-foreground bg-muted' },
  merged: { label: 'Merged', icon: GitMerge, tone: 'text-violet-600 bg-violet-50 dark:bg-violet-950/50' },
  closed: { label: 'Closed', icon: GitPullRequestClosed, tone: 'text-red-600 bg-red-50 dark:bg-red-950/50' },
};
