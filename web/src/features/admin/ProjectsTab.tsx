import { useMemo, useState } from 'react';
import { MarkdownPreview, RichText } from '@/shared/richText/RichText';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, Check, FolderGit2, KeyRound, ListChecks, Pencil, Plus } from 'lucide-react';
import { Link } from 'react-router-dom';
import { AccessLogCard, MyProjectAccess, PendingAccessRequests, ProjectAccessDialog } from './ProjectAccess';
import { BitbucketMark, GithubMark } from './IntegrationsTab';
import { Button, IconButton } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { Textarea } from '@teamup/ui/textarea';
import { FormDialog } from '@/shared/components/FormDialog';
import { projectsApi, integrationsApi, type Project } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';

/** A key suggested from a name: Photon is PHO, Beta backend is BB. */
export function suggestKey(name: string): string {
  const words = name.toUpperCase().replace(/[^A-Z0-9 ]/g, ' ').split(/\s+/).filter(Boolean);
  if (words.length === 0) return '';
  const key = words.length === 1 ? words[0].slice(0, 3) : words.map((w) => w[0]).join('').slice(0, 5);
  return /^[A-Z]/.test(key) ? key : '';
}

const KEY = /^[A-Z][A-Z0-9]{1,9}$/;

/** The organization's projects, the repositories each is made of, and their task keys. */
export function ProjectsTab({ canManage, userId }: { canManage: boolean; userId?: string }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isLoading } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list() });
  const projects = data?.data ?? [];
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Project | null>(null);
  const [choosing, setChoosing] = useState<Project | null>(null);
  const [managingAccess, setManagingAccess] = useState<Project | null>(null);
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['projects'] });

  const archive = async (p: Project) => {
    try {
      await projectsApi.archive(p.id);
      await refresh();
      toast.success(`${p.name} archived. Its tasks keep their keys.`);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not archive that project.'));
    }
  };

  if (isLoading) return <p className="text-sm text-muted-foreground">Loading projects…</p>;

  return (
    <div className="max-w-4xl space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <p className="mr-auto max-w-2xl text-small text-muted-foreground">
          A project&apos;s tasks are keyed with its key, such as <code className="rounded bg-muted px-1 font-mono text-caption">PHO-12</code>. Name the
          key in a branch, commit or pull request and it shows on the task.
        </p>
        {canManage && (
          <Button onClick={() => setCreating(true)}>
            <Plus aria-hidden="true" />
            New project
          </Button>
        )}
      </div>

      {canManage && <PendingAccessRequests />}

      {projects.length === 0 && (
        <div className="rounded-xl border border-dashed border-border px-6 py-10 text-center">
          <FolderGit2 className="mx-auto mb-2 size-6 text-muted-foreground" aria-hidden="true" />
          <p className="text-sm font-semibold">No projects yet</p>
          <p className="mt-1 text-small text-muted-foreground">{canManage ? 'Make one for each product, such as Photon or Cortex.' : 'An administrator makes them, one for each product.'}</p>
        </div>
      )}

      {/* One list, a row a project, as the task list draws its rows. */}
      {projects.length > 0 && (
        <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card" aria-label="Projects">
          {projects.map((p) => (
            <li key={p.id} className="flex flex-wrap items-start gap-x-4 gap-y-3 px-4 py-3.5 transition-colors hover:bg-accent/40">
              <span
                className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary-subtle font-mono text-caption font-semibold text-primary-subtle-foreground"
                aria-hidden="true"
              >
                {p.key.slice(0, 4)}
              </span>
              {/* At least 14rem before the buttons share its line, so a phone never squeezes the name to a sliver. */}
              <div className="min-w-0 flex-1 basis-56 space-y-1.5">
                <h3 className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-semibold">
                  <span className="break-anywhere">{p.name}</span>
                  <span className="rounded border border-border px-1.5 font-mono text-caption font-medium leading-5 text-muted-foreground">{p.key}</span>
                  <span className="text-small font-normal text-muted-foreground">{p.openTasks === 1 ? '1 open task' : `${p.openTasks} open tasks`}</span>
                </h3>
                {p.description && <RichText text={p.description} flavor="markdown" className="text-small text-muted-foreground" />}
                {p.repositories.length > 0 ? (
                  <ul className="flex flex-wrap gap-1.5" aria-label={`${p.name} repositories`}>
                    {p.repositories.map((r) => (
                      <li key={r.id}>
                        <a
                          href={r.url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="flex items-center gap-1.5 rounded-full border border-border bg-background px-2 py-0.5 text-xs font-medium hover:bg-accent"
                        >
                          {r.provider === 'bitbucket' ? <BitbucketMark small /> : <GithubMark className="h-3 w-3 text-muted-foreground" aria-hidden="true" />}
                          {r.fullName}
                        </a>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="text-xs text-muted-foreground">No repositories yet.</p>
                )}
                <MyProjectAccess project={p} userId={userId} />
              </div>
              <div className="flex shrink-0 items-center gap-1">
                {/* Everything, so a remembered My tasks hides none of the project's tasks. */}
                <Button asChild size="sm" variant="outline" aria-label={`View tasks in ${p.name}`}>
                  <Link to={`/tasks?view=all&projects=${encodeURIComponent(p.key)}&from=project`}>
                    <ListChecks aria-hidden="true" />
                    View tasks
                  </Link>
                </Button>
                {canManage && (
                  <>
                    <IconButton size="sm" label={`Access to ${p.name}`} onClick={() => setManagingAccess(p)}>
                      <KeyRound aria-hidden="true" />
                    </IconButton>
                    <IconButton size="sm" label="Repositories" title={`Repositories of ${p.name}`} onClick={() => setChoosing(p)}>
                      <FolderGit2 aria-hidden="true" />
                    </IconButton>
                    <IconButton size="sm" label={`Rename ${p.name}`} onClick={() => setEditing(p)}>
                      <Pencil aria-hidden="true" />
                    </IconButton>
                    <IconButton size="sm" label={`Archive ${p.name}`} onClick={() => archive(p)}>
                      <Archive aria-hidden="true" />
                    </IconButton>
                  </>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}

      <ProjectDialog open={creating} onOpenChange={setCreating} onDone={refresh} />
      <ProjectDialog open={!!editing} project={editing} onOpenChange={(o) => !o && setEditing(null)} onDone={refresh} />
      <RepositoriesDialog project={choosing} onClose={() => setChoosing(null)} onDone={refresh} />
      <ProjectAccessDialog project={managingAccess} onClose={() => setManagingAccess(null)} />
      {canManage && projects.length > 0 && <AccessLogCard />}
    </div>
  );
}

function ProjectDialog({
  open,
  project,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  project?: Project | null;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const [name, setName] = useState('');
  const [key, setKey] = useState('');
  const [keyTouched, setKeyTouched] = useState(false);
  const [description, setDescription] = useState('');
  const [seeded, setSeeded] = useState<string | null>(null);
  const id = project?.id ?? 'new';
  if (open && seeded !== id) {
    setSeeded(id);
    setName(project?.name ?? '');
    setKey(project?.key ?? '');
    setKeyTouched(!!project);
    setDescription(project?.description ?? '');
  }
  if (!open && seeded !== null) setSeeded(null);
  const shownKey = keyTouched ? key : suggestKey(name);

  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={project ? `Rename ${project.name}` : 'New project'}
      description={project ? 'The key stays the same, so the keys of its tasks and the branches named after them keep working.' : 'Its key starts the key of every task in it, and cannot be changed later.'}
      submitLabel={project ? 'Save' : 'Create project'}
      disabledReason={!name.trim() ? 'Give it a name' : !project && !KEY.test(shownKey) ? 'A key is 2 to 10 capitals or digits, starting with a letter' : undefined}
      onSubmit={async () => {
        if (project) await projectsApi.update(project.id, { name: name.trim(), description: description.trim() });
        else await projectsApi.create({ name: name.trim(), key: shownKey, description: description.trim() });
        onDone();
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="projectName">Name</Label>
        <Input id="projectName" value={name} onChange={(e) => setName(e.target.value)} placeholder="Photon" autoFocus />
      </div>
      {!project && (
        <div className="space-y-2">
          <Label htmlFor="projectKey">Key</Label>
          <Input
            id="projectKey"
            value={shownKey}
            onChange={(e) => {
              setKeyTouched(true);
              setKey(e.target.value.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 10));
            }}
            placeholder="PHO"
            className="font-mono uppercase"
          />
          <p className="text-xs text-muted-foreground">
            Tasks will be {shownKey || 'KEY'}-1, {shownKey || 'KEY'}-2… and a branch named {(shownKey || 'key').toLowerCase()}-1-fix-login is linked to {shownKey || 'KEY'}-1.
          </p>
        </div>
      )}
      <div className="space-y-2">
        <Label htmlFor="projectDescription">Description (optional)</Label>
        <Textarea id="projectDescription" rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        <MarkdownPreview text={description} />
      </div>
    </FormDialog>
  );
}

function RepositoriesDialog({ project, onClose, onDone }: { project: Project | null; onClose: () => void; onDone: () => void }) {
  const { data, isLoading } = useQuery({ queryKey: ['repositories'], queryFn: () => integrationsApi.repositories(), enabled: !!project });
  const repos = useMemo(() => data?.data ?? [], [data]);
  const { data: projectsData } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list(), enabled: !!project });
  const projectName = (id?: string) => projectsData?.data.find((p) => p.id === id)?.name;
  const [picked, setPicked] = useState<string[] | null>(null);
  const chosen = picked ?? (project ? repos.filter((r) => r.projectId === project.id).map((r) => r.id) : []);
  const [query, setQuery] = useState('');
  const shown = repos.filter((r) => r.fullName.toLowerCase().includes(query.trim().toLowerCase()));

  return (
    <FormDialog
      open={!!project}
      onOpenChange={(o) => {
        if (!o) {
          setPicked(null);
          setQuery('');
          onClose();
        }
      }}
      title={project ? `${project.name} repositories` : 'Repositories'}
      description="Tick the repositories this project is made of. A repository is in one project at a time."
      submitLabel="Save"
      onSubmit={async () => {
        await projectsApi.setRepositories(project!.id, chosen);
        setPicked(null);
        onDone();
      }}
    >
      {isLoading ? (
        <p className="text-sm text-muted-foreground">Loading repositories…</p>
      ) : repos.length === 0 ? (
        <p className="text-sm text-muted-foreground">No repositories yet. Connect GitHub or Bitbucket under Integrations first.</p>
      ) : (
        <div className="space-y-2">
          <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Find a repository" aria-label="Find a repository"
            onKeyDown={(e) => e.key === 'Enter' && e.preventDefault()} />
          <ul className="max-h-72 overflow-y-auto rounded-md border border-border p-1" aria-label="Repositories">
            {shown.map((r) => {
              const on = chosen.includes(r.id);
              const elsewhere = r.projectId && r.projectId !== project?.id ? projectName(r.projectId) : undefined;
              return (
                <li key={r.id}>
                  <label className={cn('flex cursor-pointer items-center gap-3 rounded-md px-2 py-1.5 hover:bg-accent', on && 'bg-primary/5')}>
                    <span className="relative flex h-4 w-4 shrink-0">
                      <input
                        type="checkbox"
                        checked={on}
                        onChange={() => setPicked(on ? chosen.filter((x) => x !== r.id) : [...chosen, r.id])}
                        className="peer h-4 w-4 cursor-pointer appearance-none rounded border border-input bg-background checked:border-primary checked:bg-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      />
                      <Check className="pointer-events-none absolute inset-0 m-auto h-3 w-3 text-primary-foreground opacity-0 peer-checked:opacity-100" strokeWidth={3} aria-hidden="true" />
                    </span>
                    {r.provider === 'bitbucket' ? <BitbucketMark small /> : <GithubMark className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />}
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm">{r.fullName}</span>
                      {elsewhere && !on && <span className="block text-xs text-muted-foreground">In {elsewhere} now</span>}
                    </span>
                  </label>
                </li>
              );
            })}
          </ul>
          <p className="text-xs text-muted-foreground">{chosen.length === 1 ? '1 chosen.' : `${chosen.length} chosen.`}</p>
        </div>
      )}
    </FormDialog>
  );
}
