import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { formatDistanceToNowStrict } from "date-fns";
import {
  CircleCheck,
  CircleX,
  LoaderCircle,
  Mail,
  TriangleExclamationPoint,
} from "lucide-react";
import { Banner } from "@teamup/ui/banner";
import { Button } from "@teamup/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@teamup/ui/card";
import { Input } from "@teamup/ui/input";
import { Label } from "@teamup/ui/label";
import { SaveBar } from "@teamup/ui/save-bar";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@teamup/ui/select";
import { Switch } from "@teamup/ui/switch";
import { useToast } from "@teamup/ui/use-toast";
import {
  healthApi,
  type HealthLine,
  type HealthReport,
  type HealthSettings,
} from "@/shared/api/client";
import { apiErrorMessage } from "@/shared/api/errors";
import { SettingsActions } from "@/features/settings/SettingsShell";
import { bytes } from "@/features/admin/SystemTab";
import { cn } from "@/shared/utils/cn";
import {
  WEEKDAYS,
  averageRate,
  scheduleText,
  settingsChanges,
  storagePercent,
  weekText,
  type ScheduleForm,
} from "./healthView";

/** One number at the top, with a line under it (HealthCheck board: the four cards). */
function Stat({
  label,
  value,
  hint,
  tone,
  testId,
}: {
  label: string;
  value: ReactNode;
  hint?: ReactNode;
  tone?: "ok" | "warn";
  testId: string;
}) {
  return (
    <Card data-testid={testId}>
      <CardContent className="p-4">
        <p className="text-sm text-muted-foreground">{label}</p>
        <p className="mt-2 flex flex-wrap items-baseline gap-x-2">
          <span className="text-2xl font-bold tabular-nums">{value}</span>
          {hint && (
            <span
              className={cn(
                "whitespace-nowrap text-sm font-semibold",
                tone === "warn"
                  ? "text-warning-subtle-foreground"
                  : "text-success",
              )}
            >
              {hint}
            </span>
          )}
        </p>
      </CardContent>
    </Card>
  );
}

function Panel({
  title,
  description,
  children,
  testId,
}: {
  title: string;
  description?: string;
  children: ReactNode;
  testId: string;
}) {
  return (
    <Card data-testid={testId}>
      <CardHeader className="pb-3">
        <CardTitle className="text-base">{title}</CardTitle>
        {description && (
          <p className="text-sm text-muted-foreground">{description}</p>
        )}
      </CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  );
}

/** What needs attention, each with where it is put right. */
function NeedsAttention({ lines }: { lines: HealthLine[] }) {
  if (lines.length === 0) {
    return (
      <p
        className="flex items-center gap-2 text-sm"
        role="status"
        data-testid="health-all-clear"
      >
        <CircleCheck
          className="h-4 w-4 shrink-0 text-success"
          aria-hidden="true"
        />
        Nothing needs attention this week.
      </p>
    );
  }
  return (
    <ul className="divide-y divide-border" aria-label="Needs attention">
      {lines.map((l) => (
        <li
          key={l.key}
          className="flex items-center gap-3 py-2.5 text-sm first:pt-0 last:pb-0"
          data-testid={`health-line-${l.key}`}
        >
          {l.tone === "alarm" ? (
            <CircleX
              className="h-4 w-4 shrink-0 text-destructive"
              aria-hidden="true"
            />
          ) : (
            <TriangleExclamationPoint
              className="h-4 w-4 shrink-0 text-warning-subtle-foreground"
              aria-hidden="true"
            />
          )}
          <span className="min-w-0 flex-1">{l.text}</span>
          <Link
            to={l.link}
            className="shrink-0 font-semibold text-primary hover:underline"
          >
            Open
          </Link>
        </li>
      ))}
    </ul>
  );
}

/** Late work by project, drawn as bars against the busiest project. */
function ByProject({ report }: { report: HealthReport }) {
  const projects = report.tasks.projects;
  if (projects.length === 0)
    return (
      <p className="text-sm text-muted-foreground">
        No overdue or stale tasks.
      </p>
    );
  const top = Math.max(...projects.map((p) => p.overdue + p.stale), 1);
  return (
    <ul className="space-y-2.5" aria-label="Late tasks by project">
      {projects.map((p) => (
        <li
          key={p.id ?? "none"}
          className="grid grid-cols-[minmax(0,7rem)_1fr] items-center gap-x-3 gap-y-0.5 text-sm sm:grid-cols-[minmax(0,8rem)_1fr_auto]"
        >
          <Link
            to={p.link}
            className="truncate hover:text-primary"
            title={p.name}
          >
            {p.name}
          </Link>
          <div
            className="flex h-2 overflow-hidden rounded-full bg-muted"
            aria-hidden="true"
          >
            <div
              className="h-full bg-warning"
              style={{ width: `${(100 * p.overdue) / top}%` }}
            />
            <div
              className="h-full bg-primary/60"
              style={{ width: `${(100 * p.stale) / top}%` }}
            />
          </div>
          <span className="col-start-2 tabular-nums text-muted-foreground sm:col-start-auto">
            {p.overdue} overdue · {p.stale} stale
          </span>
        </li>
      ))}
    </ul>
  );
}

function People({ report }: { report: HealthReport }) {
  const { notSignedIn, neverJoined, notSignedInCount, neverJoinedCount } =
    report.people;
  if (notSignedInCount + neverJoinedCount === 0)
    return (
      <p className="text-sm text-muted-foreground">
        Everybody used TeamUp this week.
      </p>
    );
  const more = (shown: number, all: number) =>
    all > shown ? (
      <li className="text-muted-foreground">and {all - shown} more</li>
    ) : null;
  return (
    <div className="space-y-3 text-sm">
      {notSignedInCount > 0 && (
        <div>
          <p className="font-medium">Not signed in for a week</p>
          <ul
            className="mt-1 space-y-0.5"
            aria-label="Not signed in for a week"
          >
            {notSignedIn.map((p) => (
              <li key={p.id} className="flex justify-between gap-2">
                <span className="truncate">{p.name}</span>
                <span className="shrink-0 text-muted-foreground">
                  {p.lastSignIn
                    ? `${formatDistanceToNowStrict(new Date(p.lastSignIn))} ago`
                    : ""}
                </span>
              </li>
            ))}
            {more(notSignedIn.length, notSignedInCount)}
          </ul>
        </div>
      )}
      {neverJoinedCount > 0 && (
        <div>
          <p className="font-medium">Invited, never signed in</p>
          <ul
            className="mt-1 space-y-0.5"
            aria-label="Invited, never signed in"
          >
            {neverJoined.map((p) => (
              <li key={p.id} className="flex justify-between gap-2">
                <span className="truncate">{p.name}</span>
                <span className="shrink-0 text-muted-foreground">
                  {p.invitedAt
                    ? `added ${formatDistanceToNowStrict(new Date(p.invitedAt))} ago`
                    : ""}
                </span>
              </li>
            ))}
            {more(neverJoined.length, neverJoinedCount)}
          </ul>
        </div>
      )}
    </div>
  );
}

function Standups({ report }: { report: HealthReport }) {
  if (report.standups.length === 0)
    return (
      <p className="text-sm text-muted-foreground">
        No stand-up takes attendance.
      </p>
    );
  return (
    <ul className="space-y-2.5" aria-label="Stand-up attendance">
      {report.standups.map((s) => (
        <li
          key={s.id}
          className="grid grid-cols-[minmax(0,7rem)_1fr] items-center gap-x-3 gap-y-0.5 text-sm sm:grid-cols-[minmax(0,8rem)_1fr_auto]"
        >
          <Link
            to={s.link}
            className="truncate hover:text-primary"
            title={s.name}
          >
            {s.name}
          </Link>
          <div
            className="h-2 overflow-hidden rounded-full bg-muted"
            aria-hidden="true"
          >
            <div
              className={cn(
                "h-full rounded-full",
                (s.rate ?? 100) < 80 ? "bg-warning" : "bg-success",
              )}
              style={{ width: `${s.rate ?? 0}%` }}
            />
          </div>
          <span
            className={cn(
              "col-start-2 tabular-nums sm:col-start-auto",
              (s.rate ?? 100) < 80
                ? "font-semibold text-warning-subtle-foreground"
                : "text-muted-foreground",
            )}
          >
            {s.rate == null ? "nobody expected" : `${s.rate}% attended`}
          </span>
        </li>
      ))}
    </ul>
  );
}

function Row({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex justify-between gap-3 py-1.5 text-sm">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="tabular-nums">{value}</dd>
    </div>
  );
}

function ServerAndFiles({ report }: { report: HealthReport }) {
  const s = report.server;
  const disk =
    s.diskTotalBytes && s.diskFreeBytes != null
      ? `${bytes(s.diskFreeBytes)} free of ${bytes(s.diskTotalBytes)}`
      : "not available";
  const failed = report.jobs.reduce((n, j) => n + j.count, 0);
  return (
    <dl className="divide-y divide-border">
      <Row label="Server disk" value={disk} />
      <Row
        label="Database"
        value={
          s.databaseBytes == null ? "not available" : bytes(s.databaseBytes)
        }
      />
      <Row label="Files not checked for viruses" value={report.unscanned} />
      <Row label="Emails TeamUp could not send" value={report.emailFailed} />
      {report.mail && (
        <Row label="Mail messages not sent" value={report.mail.failed} />
      )}
      <Row
        label="Notifications that did not arrive"
        value={report.pushFailed}
      />
      <Row label="Background work that failed" value={failed} />
      <Row label="Leave waiting over 2 days" value={report.leaveCount} />
    </dl>
  );
}

const formOf = (s: HealthSettings): ScheduleForm => ({
  emailOn: s.emailOn,
  weekday: s.weekday,
  time: s.time,
});

/** The weekly email: on or off, and the day and time it goes out. */
function WeeklyEmail({ settings }: { settings: HealthSettings }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [form, setForm] = useState<ScheduleForm>(formOf(settings));
  const [saving, setSaving] = useState(false);
  useEffect(() => setForm(formOf(settings)), [settings]);
  const changed = settingsChanges(formOf(settings), form);

  const save = async () => {
    setSaving(true);
    try {
      const { data } = await healthApi.saveSettings(form);
      queryClient.setQueryData(["health-settings"], { data });
      toast.success("The weekly email is saved.");
    } catch (err) {
      toast.error(apiErrorMessage(err, "The weekly email could not be saved."));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Panel
      title="Weekly email"
      description={`Sent to everybody who may change the organization's settings. Times are in ${settings.timeZone}.`}
      testId="health-weekly-email"
    >
      <div className="space-y-4">
        {!settings.canSend && (
          <Banner
            tone="warning"
            action={<Link to="/organization?tab=email">Set up Email</Link>}
          >
            TeamUp cannot send email yet, so the weekly email waits until it
            can.
          </Banner>
        )}
        <div className="flex items-center justify-between gap-3">
          <Label htmlFor="health-email-on">
            Email the health check every week
          </Label>
          <Switch
            id="health-email-on"
            checked={form.emailOn}
            onCheckedChange={(v) => setForm({ ...form, emailOn: v })}
          />
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="health-day">Day</Label>
            <Select
              value={String(form.weekday)}
              onValueChange={(v) => setForm({ ...form, weekday: Number(v) })}
              disabled={!form.emailOn}
            >
              <SelectTrigger id="health-day" aria-label="Day">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {WEEKDAYS.map((d, i) => (
                  <SelectItem key={d} value={String(i)}>
                    {d}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="health-time">Time</Label>
            <Input
              id="health-time"
              type="time"
              value={form.time}
              disabled={!form.emailOn}
              onChange={(e) => setForm({ ...form, time: e.target.value })}
            />
          </div>
        </div>
        <p className="text-xs text-muted-foreground">
          {settings.lastSent
            ? `Last sent ${formatDistanceToNowStrict(new Date(settings.lastSent))} ago.`
            : "Not sent yet."}
        </p>
        <SaveBar
          dirty={changed.length > 0}
          changed={changed}
          saving={saving}
          onSave={() => save()}
          onDiscard={() => setForm(formOf(settings))}
        />
      </div>
    </Panel>
  );
}

/**
 * The weekly health check (Idea 16): what in the last 7 days needs an
 * administrator, each line linking to where it is put right. The same lines
 * are emailed to administrators every week.
 */
export function HealthTab() {
  const toast = useToast();
  const [sending, setSending] = useState(false);
  const report = useQuery({
    queryKey: ["health"],
    queryFn: () => healthApi.get(),
  });
  const settings = useQuery({
    queryKey: ["health-settings"],
    queryFn: () => healthApi.settings(),
  });

  const sendNow = async () => {
    setSending(true);
    try {
      await healthApi.sendNow();
      toast.success("The health check is on its way to your inbox.");
    } catch (err) {
      toast.error(
        apiErrorMessage(err, "The health check could not be emailed."),
      );
    } finally {
      setSending(false);
    }
  };

  if (report.isPending) {
    return (
      <div className="flex justify-center py-16">
        <LoaderCircle
          className="h-6 w-6 animate-spin text-muted-foreground"
          aria-label="Loading"
        />
      </div>
    );
  }
  if (report.error || !report.data) {
    return (
      <Banner
        tone="danger"
        title="Could not read the health check"
        action={
          <Button variant="link" onClick={() => void report.refetch()}>
            Try again
          </Button>
        }
      >
        {apiErrorMessage(report.error, "The server did not answer.")}
      </Banner>
    );
  }
  const r = report.data.data;
  const s = settings.data?.data;
  const rate = averageRate(r.standups);
  const storage = storagePercent(r.storage);

  return (
    <div className="mx-auto max-w-5xl space-y-4" data-testid="health-tab">
      <SettingsActions>
        <Button
          variant="outline"
          onClick={() => void sendNow()}
          aria-busy={sending}
          disabled={sending}
        >
          <Mail aria-hidden="true" />
          Email me now
        </Button>
      </SettingsActions>
      <p className="text-sm text-muted-foreground" data-testid="health-week">
        Week of {weekText(r.from, r.to)}
        {s ? ` · ${scheduleText(s)}` : ""}
      </p>

      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Stat
          testId="health-stat-overdue"
          label="Overdue tasks"
          value={r.tasks.overdue}
          hint={r.tasks.stale > 0 ? `${r.tasks.stale} stale` : undefined}
          tone="warn"
        />
        <Stat
          testId="health-stat-people"
          label="Not signed in this week"
          value={r.people.notSignedInCount + r.people.neverJoinedCount}
          hint={
            r.people.neverJoinedCount > 0
              ? `${r.people.neverJoinedCount} never joined`
              : undefined
          }
          tone="warn"
        />
        <Stat
          testId="health-stat-standups"
          label="Stand-up attendance"
          value={rate == null ? "–" : `${rate}%`}
          hint={rate == null ? undefined : rate < 80 ? "low" : "good"}
          tone={rate != null && rate < 80 ? "warn" : "ok"}
        />
        <Stat
          testId="health-stat-storage"
          label={storage == null ? "Storage used" : "Storage used of the quota"}
          value={storage == null ? bytes(r.storage.usedBytes) : `${storage}%`}
          hint={`${bytes(r.storage.growthBytes)} this week`}
          tone={storage != null && storage >= 80 ? "warn" : "ok"}
        />
      </div>

      <div className="grid gap-4 lg:grid-cols-[3fr_2fr]">
        <Panel
          title="Late work by project"
          description="Overdue, and open with no change in 2 weeks"
          testId="health-projects"
        >
          <ByProject report={r} />
        </Panel>
        <Panel title="Needs attention" testId="health-attention">
          <NeedsAttention lines={r.lines} />
        </Panel>
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        <Panel
          title="Stand-ups"
          description="Stand-ups that take attendance, this week"
          testId="health-standups"
        >
          <Standups report={r} />
        </Panel>
        <Panel title="People" testId="health-people">
          <People report={r} />
        </Panel>
        <Panel title="Server, files and delivery" testId="health-server">
          <ServerAndFiles report={r} />
        </Panel>
        {s ? (
          <WeeklyEmail settings={s} />
        ) : settings.isError ? (
          <Panel title="Weekly email" testId="health-weekly-email">
            <Banner
              tone="danger"
              action={
                <Button variant="link" onClick={() => void settings.refetch()}>
                  Try again
                </Button>
              }
            >
              The weekly email's settings could not be read.
            </Banner>
          </Panel>
        ) : null}
      </div>

      <p className="text-xs text-muted-foreground">
        Counts from the last 7 days. Only administrators see this page and get
        the email.
      </p>
    </div>
  );
}
