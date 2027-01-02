import { useState, type ReactNode } from 'react';
import { CheckSquare, Plus, Search, Trash2, Video } from 'lucide-react';
import { Badge, UnreadCount, UnreadDot } from '@teamup/ui/badge';
import { Banner } from '@teamup/ui/banner';
import { Button, IconButton } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { Field } from '@teamup/ui/field';
import { Input } from '@teamup/ui/input';
import { Kbd } from '@teamup/ui/kbd';
import { ListRow } from '@teamup/ui/list-row';
import { SegmentedControl } from '@teamup/ui/segmented-control';
import { Skeleton } from '@teamup/ui/skeleton';
import { TaskStatusIcon, TASK_STATUS_LOOK } from '@teamup/ui/status-icon';
import { Switch } from '@teamup/ui/switch';
import { Tabs, TabsList, TabsTrigger } from '@teamup/ui/tabs';
import { Label } from '@teamup/ui/label';

function Panel({ title, children, note }: { title: string; children: ReactNode; note?: string }) {
  return (
    <section className="min-w-0 rounded-xl border bg-card p-5 shadow-raised">
      <h2 className="mb-4 text-small font-semibold">{title}</h2>
      <div className="space-y-3">{children}</div>
      {note && <p className="mt-4 text-caption text-muted-foreground">{note}</p>}
    </section>
  );
}

const TONES = ['primary', 'muted', 'success', 'warning', 'destructive', 'info'] as const;
const SWATCH: Record<(typeof TONES)[number], string[]> = {
  primary: ['bg-primary-subtle', 'bg-primary/40', 'bg-primary', 'bg-primary-subtle-foreground'],
  muted: ['bg-muted', 'bg-border', 'bg-muted-foreground', 'bg-foreground'],
  success: ['bg-success-subtle', 'bg-success/40', 'bg-success', 'bg-success-subtle-foreground'],
  warning: ['bg-warning-subtle', 'bg-warning/40', 'bg-warning', 'bg-warning-subtle-foreground'],
  destructive: ['bg-destructive-subtle', 'bg-destructive/40', 'bg-destructive', 'bg-destructive-subtle-foreground'],
  info: ['bg-info-subtle', 'bg-info/40', 'bg-info', 'bg-info-subtle-foreground'],
};

export function LibraryPreview() {
  const [span, setSpan] = useState<'whole' | 'half'>('whole');
  const [camera, setCamera] = useState(true);
  return (
    <main className="min-h-screen bg-background px-6 py-10 text-foreground sm:px-12">
      <header className="mb-8 max-w-3xl">
        <h1 className="text-title font-semibold tracking-tight">The TeamUp library</h1>
        <p className="mt-2 text-body text-muted-foreground">
          Every screen is built from these pieces. Change a token and chat, calls, tasks and settings change together, in
          light and dark.
        </p>
      </header>
      <div className="grid gap-6 lg:grid-cols-3">
        <Panel title="Colour tones" note="Subtle fill, edge, solid, and text on the subtle fill.">
          {TONES.map((tone) => (
            <div key={tone} className="flex items-center gap-3">
              <span className="w-24 text-small capitalize">{tone === 'destructive' ? 'Danger' : tone}</span>
              <div className="flex flex-1 overflow-hidden rounded-md">
                {SWATCH[tone].map((c) => (
                  <span key={c} className={`h-7 flex-1 ${c}`} />
                ))}
              </div>
            </div>
          ))}
        </Panel>

        <Panel title="Type scale">
          {(
            [
              ['title', 'text-title', 'Release 2.14'],
              ['page', 'text-page', 'Members'],
              ['section', 'text-section', 'Tasks'],
              ['large', 'text-large', 'Release 2.14 check'],
              ['body', 'text-body', 'Ship today, fix the reconnect.'],
              ['small', 'text-small', 'Due Friday · Alice Archer'],
              ['caption', 'text-caption', 'PHO-212 · 3 replies'],
            ] as const
          ).map(([size, className, text]) => (
            <div key={size} className="flex items-baseline gap-4">
              <span className="w-16 shrink-0 text-caption text-muted-foreground">{size}</span>
              <span className={`${className} font-semibold`}>{text}</span>
            </div>
          ))}
        </Panel>

        <Panel title="Button and IconButton">
          <div className="flex flex-wrap items-center gap-2">
            <Button>Primary</Button>
            <Button variant="outline">Secondary</Button>
            <Button variant="ghost">Quiet</Button>
            <Button variant="destructive">
              <Trash2 aria-hidden="true" />
              Delete 3 files
            </Button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button disabled>Disabled</Button>
            <Button busy>Saving</Button>
            <Button onClick={() => new Promise((r) => setTimeout(r, 1500))}>Press me</Button>
            <IconButton label="Search">
              <Search />
            </IconButton>
            <IconButton label="New" variant="outline" size="sm">
              <Plus />
            </IconButton>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm">
              <Video aria-hidden="true" />
              Create meeting
            </Button>
            <SegmentedControl<'whole' | 'half'>
              label="How long"
              value={span}
              onChange={setSpan}
              options={[
                { value: 'whole', label: 'Whole days' },
                { value: 'half', label: 'Half a day' },
              ]}
            />
          </div>
        </Panel>

        <Panel title="Status, badges and counts" note="Shape plus colour, so status reads without colour.">
          <div className="flex flex-wrap gap-x-4 gap-y-2">
            {Object.entries(TASK_STATUS_LOOK).map(([id, look]) => (
              <span key={id} className="inline-flex items-center gap-1.5 text-small">
                <TaskStatusIcon status={id} decorative />
                {look.label}
              </span>
            ))}
          </div>
          <div className="flex flex-wrap gap-1.5">
            <Badge variant="success">Approved</Badge>
            <Badge variant="success">Present</Badge>
            <Badge variant="warning">Late</Badge>
            <Badge variant="warning">Pending</Badge>
            <Badge variant="destructive">Absent</Badge>
            <Badge variant="info">Guest</Badge>
            <Badge variant="secondary">Invited</Badge>
            <Badge>Admin</Badge>
            <Badge variant="outline">built in</Badge>
          </div>
          <div className="flex items-center gap-4 text-small">
            <span className="inline-flex items-center gap-2">
              Activity <UnreadCount count={6} label="6 new" />
            </span>
            <span className="inline-flex items-center gap-2">
              Chat <UnreadDot label="New messages" />
            </span>
            <span className="inline-flex items-center gap-2">
              Search <Kbd>⌘K</Kbd>
            </span>
          </div>
        </Panel>

        <Panel title="Fields">
          <Field label="Task title" hint="What needs doing, in a few words.">
            <Input placeholder="Reconnect loops on 2G" />
          </Field>
          <Field label="Email" error="Use an address like asha@cognecto.com." required>
            <Input type="email" defaultValue="asha@" autoComplete="email" inputMode="email" />
          </Field>
          <div className="flex items-center gap-2">
            <Switch id="camera" checked={camera} onCheckedChange={setCamera} />
            <Label htmlFor="camera">Camera on</Label>
          </div>
        </Panel>

        <Panel title="Tabs">
          <Tabs defaultValue="mine">
            <TabsList>
              <TabsTrigger value="mine">My tasks</TabsTrigger>
              <TabsTrigger value="team">My team</TabsTrigger>
              <TabsTrigger value="all">Everything</TabsTrigger>
            </TabsList>
          </Tabs>
        </Panel>

        <Panel title="List rows">
          <div className="-mx-5 divide-y border-y">
            <ListRow
              unread
              leading={<span className="flex size-9 items-center justify-center rounded-full bg-primary-subtle text-small font-semibold text-primary-subtle-foreground">AA</span>}
              title="Alice mentioned you"
              subtitle="Ran them. One flaky reconnect on a weak network."
              meta="# platform"
              trailing="11:20"
            />
            <ListRow
              unread={false}
              selected
              leading={<span className="flex size-9 items-center justify-center rounded-full bg-muted text-small font-semibold">PL</span>}
              title="Leave request from Pat"
              subtitle="Jan 5 – Jan 7 · Casual leave"
              trailing="09:40"
            />
          </div>
        </Panel>

        <Panel title="Banners">
          <Banner tone="warning" action={<Button variant="link" size="sm">Turn video back on</Button>}>
            Weak connection. Video is paused so your voice stays clear.
          </Banner>
          <Banner tone="danger" title="Recording failed" onDismiss={() => undefined}>
            The recording stopped at 12:04. What came before is saved.
          </Banner>
          <Banner tone="success">Invitation sent to 4 people.</Banner>
        </Panel>

        <Panel title="Empty and loading">
          <EmptyState
            icon={<CheckSquare />}
            title="No tasks match these filters"
            actions={
              <>
                <Button variant="outline" size="sm">
                  Clear filters
                </Button>
                <Button size="sm">
                  <Plus aria-hidden="true" />
                  New task
                </Button>
              </>
            }
          >
            Try fewer filters, or make a task for this project.
          </EmptyState>
          <div className="flex items-center gap-3">
            <Skeleton className="size-9 rounded-full" />
            <div className="flex-1 space-y-2">
              <Skeleton className="h-3 w-2/5" />
              <Skeleton className="h-3 w-2/3" />
            </div>
          </div>
        </Panel>
      </div>
    </main>
  );
}
