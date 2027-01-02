import { useState, type ReactNode } from 'react';
import { CheckSquare, ChevronDown, MoreHorizontal, Plus, Trash2, Video } from 'lucide-react';
import { Badge } from '@teamup/ui/badge';
import { Banner } from '@teamup/ui/banner';
import { Button, IconButton } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { Field } from '@teamup/ui/field';
import { Input } from '@teamup/ui/input';
import { SegmentedControl } from '@teamup/ui/segmented-control';
import { Skeleton } from '@teamup/ui/skeleton';
import { TaskStatusIcon, TASK_STATUS_LOOK } from '@teamup/ui/status-icon';
import { Switch } from '@teamup/ui/switch';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@teamup/ui/select';
import { Label } from '@teamup/ui/label';

function Panel({ title, children, note }: { title: string; children: ReactNode; note?: string }) {
  return (
    <section className="min-w-0 rounded-2xl border bg-card p-5">
      {title && <h2 className="mb-4 text-body font-semibold">{title}</h2>}
      <div className="space-y-3">{children}</div>
      {note && <p className="mt-4 text-caption text-muted-foreground">{note}</p>}
    </section>
  );
}

const TONES = ['primary', 'muted', 'success', 'warning', 'destructive', 'info'] as const;
const TONE_NAMES: Record<(typeof TONES)[number], string> = {
  primary: 'Accent',
  muted: 'Neutral',
  success: 'Success',
  warning: 'Warning',
  destructive: 'Danger',
  info: 'Info',
};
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
        <h1 className="text-title font-bold tracking-tight">The TeamUp library</h1>
        <p className="mt-2 text-body text-muted-foreground">
          Every screen is built only from these pieces. Change a token here and chat, calls, tasks and settings all change
          together, in light and dark.
        </p>
      </header>
      <div className="grid gap-6 lg:grid-cols-3">
        <Panel title="Colour tones" note="Each tone: subtle background, border, solid, text.">
          {TONES.map((tone) => (
            <div key={tone} className="flex items-center gap-3">
              <span className="w-24 text-small">{TONE_NAMES[tone]}</span>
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
              ['title', 'text-title font-bold', 'Release 2.14'],
              ['page', 'text-page font-bold', 'Members'],
              ['section', 'text-section font-bold', 'Tasks'],
              ['large', 'text-large font-semibold', 'Release 2.14 check'],
              ['body', 'text-body', 'Ship today, fix the reconnect.'],
              ['small', 'text-small', 'Due Friday · Alice Archer'],
              ['caption', 'text-caption font-semibold', 'PHO-212 · 3 replies'],
            ] as const
          ).map(([size, className, text]) => (
            <div key={size} className="flex items-baseline gap-4">
              <span className="w-20 shrink-0 text-caption text-muted-foreground">{size}</span>
              <span className={className}>{text}</span>
            </div>
          ))}
        </Panel>

        <Panel title="Size, radius, elevation">
          <div className="flex flex-wrap items-center gap-3">
            <span className="flex h-7 items-center rounded-md bg-primary-subtle px-4 text-small">28 sm</span>
            <span className="flex h-8 items-center rounded-md bg-primary/25 px-4 text-small">32 md</span>
            <span className="flex h-9 items-center rounded-md bg-primary/40 px-4 text-small">36 lg</span>
            <span className="flex size-12 items-center justify-center rounded-full bg-foreground text-small text-background">call</span>
          </div>
          <div className="grid grid-cols-3 gap-3">
            <span className="flex h-14 items-center justify-center rounded-md border text-small">radius 6</span>
            <span className="flex h-14 items-center justify-center rounded-[10px] border text-small">radius 10</span>
            <span className="flex h-14 items-center justify-center rounded-2xl border text-small">radius 16</span>
            <span className="flex h-14 items-center justify-center rounded-lg bg-card text-small shadow-raised">raised</span>
            <span className="flex h-14 items-center justify-center rounded-lg bg-card text-small shadow-menu">menu</span>
            <span className="flex h-14 items-center justify-center rounded-lg bg-card text-small shadow-dialog">dialog</span>
          </div>
        </Panel>

        <Panel title="Button and IconButton" note="Replaces 147 hand-built buttons and 4+ segmented controls.">
          <div className="flex flex-wrap items-center gap-2">
            <Button>Primary</Button>
            <Button variant="outline">Secondary</Button>
            <Button variant="ghost">Quiet</Button>
          </div>
          <div>
            <Button variant="destructive">
              <Trash2 aria-hidden="true" />
              Delete 3 files
            </Button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button disabled>Disabled</Button>
            <Button className="ring-2 ring-ring ring-offset-2 ring-offset-background">Focus ring</Button>
            <IconButton label="More" variant="outline" size="sm">
              <MoreHorizontal />
            </IconButton>
          </div>
          <div className="flex">
            <Button variant="outline" className="rounded-r-none">
              <Video aria-hidden="true" />
              Create meeting
            </Button>
            <IconButton label="More ways to create" variant="outline" className="-ml-px rounded-l-none">
              <ChevronDown />
            </IconButton>
          </div>
          <SegmentedControl<'whole' | 'half'>
            label="How long"
            value={span}
            onChange={setSpan}
            options={[
              { value: 'whole', label: 'Whole days' },
              { value: 'half', label: 'Half a day' },
            ]}
          />
        </Panel>

        <Panel
          title="StatusIcon and StatusBadge"
          note="Shape plus colour, so status reads without colour. One tone map for tasks, leave, attendance, calls, keys and feeds."
        >
          <div className="flex flex-wrap gap-x-4 gap-y-3">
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
            <Badge variant="destructive">Revoked</Badge>
            <Badge variant="info">Guest</Badge>
            <Badge variant="secondary">Invited</Badge>
          </div>
        </Panel>

        <Panel title="Fields">
          <Field label="Task title">
            <Input />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Due date">
              <Input type="date" defaultValue="2027-01-02" />
            </Field>
            <Field label="Priority">
              <Select defaultValue="high">
                <SelectTrigger aria-label="Priority">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="low">Low</SelectItem>
                  <SelectItem value="medium">Medium</SelectItem>
                  <SelectItem value="high">High</SelectItem>
                </SelectContent>
              </Select>
            </Field>
          </div>
          <div className="flex flex-wrap items-center gap-6">
            <label className="inline-flex items-center gap-2 text-small">
              <input type="checkbox" className="size-4 accent-primary" />
              Notify followers
            </label>
            <div className="flex items-center gap-2">
              <Switch id="camera" checked={camera} onCheckedChange={setCamera} />
              <Label htmlFor="camera">Camera on</Label>
            </div>
          </div>
          <p className="text-caption text-destructive">Use at least 12 characters.</p>
        </Panel>

        <Panel title="Loading: Skeleton after 300ms" note="Shaped like the real content. Replaces 5 loading styles.">
          {[0.5, 0.35, 0.6].map((w, i) => (
            <div key={i} className="flex items-center gap-3">
              <Skeleton className="size-8 rounded-full" />
              <div className="flex-1 space-y-2">
                <Skeleton className="h-2.5" style={{ width: `${w * 100}%` }} />
                <Skeleton className="h-2.5 w-4/5" />
              </div>
            </div>
          ))}
        </Panel>

        <Panel title="" note="EmptyState: what goes here, why it is empty, one action.">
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
        </Panel>

        <Panel title="Undo instead of confirm" note="Banner with tones, one look for every notice (recording, low connection, storage, outage).">
          <div className="flex items-center gap-3 rounded-xl bg-foreground px-4 py-3 text-small text-background shadow-menu">
            <span className="flex-1">Task PHO-216 deleted</span>
            <Button size="sm" variant="secondary">
              Undo
            </Button>
            <span className="text-caption opacity-70">8s</span>
          </div>
          <Banner tone="warning" action={<Button variant="link" size="sm">Turn video back on</Button>}>
            Weak connection. Video is paused so your voice stays clear.
          </Banner>
        </Panel>
      </div>
    </main>
  );
}
