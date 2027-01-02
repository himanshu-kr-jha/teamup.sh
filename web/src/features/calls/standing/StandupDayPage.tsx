import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { format } from "date-fns";
import {
  ArrowLeft,
  Check,
  GitBranch,
  GitPullRequest,
  LoaderCircle,
  MessageSquare,
  MessagesSquare,
  RefreshCw,
  SquareCheck,
  Video,
} from "lucide-react";
import { Badge } from "@teamup/ui/badge";
import { Button } from "@teamup/ui/button";
import { Card, CardContent } from "@teamup/ui/card";
import { EmptyState } from "@teamup/ui/empty-state";
import { SkeletonRows } from "@teamup/ui/skeleton";
import { Textarea } from "@teamup/ui/textarea";
import { useToast } from "@teamup/ui/use-toast";
import {
  standupApi,
  type StandupDay,
  type StandupSource,
  type StandupUpdate,
} from "@/shared/api/client";
import { apiErrorMessage } from "@/shared/api/errors";
import { UserAvatar } from "@/shared/components/UserAvatar";
import { cn } from "@/shared/utils/cn";
import { useAuth } from "@/features/auth/AuthProvider";
import { useJoinStanding } from "./StandingMeetings";
import {
  firstLine,
  hasWords,
  postedCount,
  standupDayKey,
  statusLabel,
  statusLine,
  useStandupLive,
} from "./standupUpdates";

/**
 * One day of a stand-up (Idea 14, a stand-up that writes itself): your update,
 * drafted before the call from your own work, to check, edit and post or skip;
 * and beside it what the rest of the team posted. A draft is yours alone until
 * you post it.
 */
export function StandupDayPage() {
  const { id = "" } = useParams();
  useStandupLive(id);
  const { joinStanding } = useJoinStanding();
  const {
    data: day,
    error,
    isPending,
    refetch,
  } = useQuery({
    queryKey: standupDayKey(id),
    queryFn: () => standupApi.day(id),
    enabled: !!id,
  });

  return (
    <div className="h-full overflow-y-auto">
      <section
        aria-labelledby="standupDayHeading"
        className="mx-auto max-w-6xl space-y-4 p-3 md:p-6"
      >
        <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border pb-3">
          <div className="flex min-w-0 items-baseline gap-3">
            <Link
              to="/meetings/standups"
              className="self-center rounded-md p-1 text-muted-foreground hover:bg-accent hover:text-foreground"
              aria-label="All stand-ups"
            >
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            </Link>
            <h2
              id="standupDayHeading"
              className="break-anywhere text-large font-semibold"
            >
              {day?.name ?? "Stand-up"}
            </h2>
            {day && (
              <p
                className="text-small text-muted-foreground"
                data-testid="standup-when"
              >
                {format(new Date(`${day.date}T00:00:00`), "EEEE MMM d")} ·{" "}
                {format(new Date(day.startsAt), "HH:mm")} · {day.team.length}{" "}
                {day.team.length === 1 ? "person" : "people"}
              </p>
            )}
          </div>
          {day?.canPost && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => void joinStanding(id)}
            >
              <Video className="mr-1 h-4 w-4" aria-hidden="true" />
              Join the call
            </Button>
          )}
        </div>

        {isPending ? (
          <SkeletonRows rows={4} label="Loading the stand-up" />
        ) : error ? (
          <div
            role="alert"
            className="flex flex-wrap items-center gap-3 rounded-lg border border-border px-3 py-2 text-small"
          >
            {apiErrorMessage(error, "Could not load this stand-up.")}
            <Button variant="outline" size="sm" onClick={() => refetch()}>
              Try again
            </Button>
          </div>
        ) : day ? (
          <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_380px]">
            <div className="min-w-0">
              {!day.draftsOn ? (
                <EmptyState
                  icon={<MessagesSquare />}
                  title="Updates are off for this stand-up"
                >
                  Whoever manages it can switch on drafted updates in its
                  settings.
                </EmptyState>
              ) : day.holiday ? (
                <EmptyState
                  icon={<MessagesSquare />}
                  title={`${day.holiday}: no stand-up today`}
                >
                  Nobody is asked for an update on a holiday.
                </EmptyState>
              ) : day.canPost ? (
                <MyUpdate day={day} meetingId={id} />
              ) : (
                <EmptyState
                  icon={<MessagesSquare />}
                  title="Not one of your stand-ups"
                >
                  You can read what the team posted. Only the people it is for
                  write an update.
                </EmptyState>
              )}
            </div>
            <TeamUpdates day={day} />
          </div>
        ) : null}
      </section>
    </div>
  );
}

const SOURCE_ICONS: Record<StandupSource["kind"], typeof SquareCheck> = {
  task: SquareCheck,
  comment: MessageSquare,
  pr: GitPullRequest,
  branch: GitBranch,
  message: MessagesSquare,
};

const PARTS = [
  { key: "yesterday", label: "Yesterday" },
  { key: "today", label: "Today" },
  { key: "blocked", label: "Blocked" },
] as const;

type Parts = Pick<StandupUpdate, "yesterday" | "today" | "blocked">;

/** Your update for the day: written for you if it is not yet, then yours to check and post. */
function MyUpdate({ day, meetingId }: { day: StandupDay; meetingId: string }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const { user } = useAuth();
  const mine = day.mine;
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState<Parts>({
    yesterday: "",
    today: "",
    blocked: "",
  });
  const asked = useRef(false);

  const refresh = (update: StandupUpdate) => {
    queryClient.setQueryData<StandupDay>(standupDayKey(meetingId), (d) =>
      d ? { ...d, mine: update } : d,
    );
    void queryClient.invalidateQueries({
      queryKey: ["standup-day", meetingId],
    });
  };

  // Opened before the server wrote it: it is written now.
  const drafting = useMutation({
    mutationFn: (again: boolean) => standupApi.draft(meetingId, again),
    onSuccess: refresh,
    onError: (err) =>
      toast.error(apiErrorMessage(err, "Could not write your draft.")),
  });
  useEffect(() => {
    if (!mine && !asked.current) {
      asked.current = true;
      drafting.mutate(false);
    }
  }, [mine, drafting]);

  const post = useMutation({
    mutationFn: ({ yesterday, today, blocked }: Parts) =>
      standupApi.post(meetingId, { date: day.date, yesterday, today, blocked }),
    onSuccess: (u) => {
      refresh(u);
      setEditing(false);
      toast.success("Your update is posted.");
    },
    onError: (err) =>
      toast.error(apiErrorMessage(err, "Could not post your update.")),
  });
  const save = useMutation({
    mutationFn: ({ yesterday, today, blocked }: Parts) =>
      standupApi.save(meetingId, { date: day.date, yesterday, today, blocked }),
    onSuccess: (u) => {
      refresh(u);
      setEditing(false);
    },
    onError: (err) =>
      toast.error(apiErrorMessage(err, "Could not save your update.")),
  });
  const skip = useMutation({
    mutationFn: () => standupApi.skip(meetingId, day.date),
    onSuccess: refresh,
    onError: (err) =>
      toast.error(apiErrorMessage(err, "Could not skip today.")),
  });

  if (!mine) {
    return (
      <Card>
        <CardContent
          className="flex items-center gap-2 p-5 text-small text-muted-foreground"
          role="status"
        >
          <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
          Writing your update from your work since the last stand-up…
        </CardContent>
      </Card>
    );
  }

  const startEditing = () => {
    setText({
      yesterday: mine.yesterday,
      today: mine.today,
      blocked: mine.blocked,
    });
    setEditing(true);
  };
  const busy =
    post.isPending || save.isPending || skip.isPending || drafting.isPending;
  const posted = mine.state === "posted";
  const sources = mine.sources ?? [];
  const title = posted
    ? "Your update"
    : mine.writtenBy === "ai"
      ? "Your update, drafted from your work"
      : "Your update, listed from your work";

  return (
    <Card
      className="border-primary/40 shadow-raised ring-4 ring-primary/10"
      data-testid="my-standup"
    >
      <CardContent className="space-y-4 p-5">
        <div className="flex items-center gap-3">
          <UserAvatar name={user?.name} className="h-8 w-8" decorative />
          <h3 className="min-w-0 flex-1 text-body font-semibold">{title}</h3>
          {posted ? (
            <Badge variant="success">
              Posted
              {mine.postedAt
                ? ` ${format(new Date(mine.postedAt), "HH:mm")}`
                : ""}
            </Badge>
          ) : mine.state === "skipped" ? (
            <Badge variant="secondary">Skipped today</Badge>
          ) : (
            <Badge variant="success">Draft</Badge>
          )}
        </div>

        {editing ? (
          <div className="space-y-3">
            {PARTS.map((p) => (
              <label
                key={p.key}
                className="grid gap-1 md:grid-cols-[110px_minmax(0,1fr)] md:gap-4"
              >
                <span className="pt-2 text-small font-semibold text-muted-foreground">
                  {p.label}
                </span>
                <Textarea
                  aria-label={p.label}
                  rows={p.key === "blocked" ? 2 : 3}
                  value={text[p.key]}
                  onChange={(e) =>
                    setText({ ...text, [p.key]: e.target.value })
                  }
                />
              </label>
            ))}
          </div>
        ) : (
          <dl className="space-y-3">
            {PARTS.map((p) => (
              <div
                key={p.key}
                className="grid gap-1 md:grid-cols-[110px_minmax(0,1fr)] md:gap-4"
              >
                <dt className="text-small font-semibold text-muted-foreground">
                  {p.label}
                </dt>
                <dd
                  className={cn(
                    "whitespace-pre-line break-anywhere text-body",
                    !mine[p.key] && "text-muted-foreground",
                  )}
                  data-testid={`my-${p.key}`}
                >
                  {mine[p.key] ||
                    (p.key === "blocked"
                      ? "Nothing"
                      : "Nothing found since the last stand-up")}
                </dd>
              </div>
            ))}
          </dl>
        )}

        {sources.length > 0 && !editing && (
          <div className="border-t border-border pt-3">
            <h4 className="mb-2 text-caption font-semibold text-muted-foreground">
              Built from
            </h4>
            <ul className="space-y-1.5" aria-label="Built from">
              {sources.slice(0, 8).map((s, i) => {
                const Icon = SOURCE_ICONS[s.kind] ?? SquareCheck;
                const label = (
                  <>
                    <span className="break-anywhere">{s.text}</span>
                    {s.at && (
                      <span className="shrink-0 text-muted-foreground">
                        {" "}
                        · {format(new Date(s.at), "HH:mm")}
                      </span>
                    )}
                  </>
                );
                return (
                  <li key={i} className="flex items-center gap-2 text-small">
                    <span className="grid size-5 shrink-0 place-items-center rounded-md bg-secondary text-muted-foreground">
                      <Icon className="h-3 w-3" aria-hidden="true" />
                    </span>
                    {s.link?.startsWith("/") ? (
                      <Link
                        to={s.link}
                        className="min-w-0 truncate hover:underline"
                      >
                        {label}
                      </Link>
                    ) : s.link ? (
                      <a
                        href={s.link}
                        target="_blank"
                        rel="noreferrer"
                        className="min-w-0 truncate hover:underline"
                      >
                        {label}
                      </a>
                    ) : (
                      <span className="min-w-0 truncate">{label}</span>
                    )}
                  </li>
                );
              })}
            </ul>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2 border-t border-border pt-3">
          {editing ? (
            <>
              {posted ? (
                <Button
                  size="sm"
                  disabled={busy || !hasWords(text)}
                  onClick={() => save.mutate(text)}
                >
                  <Check className="mr-1 h-4 w-4" aria-hidden="true" />
                  Save
                </Button>
              ) : (
                <Button
                  size="sm"
                  disabled={busy || !hasWords(text)}
                  onClick={() => post.mutate(text)}
                >
                  <Check className="mr-1 h-4 w-4" aria-hidden="true" />
                  Post update
                </Button>
              )}
              {!posted && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={busy}
                  onClick={() => save.mutate(text)}
                >
                  Keep as draft
                </Button>
              )}
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                onClick={() => setEditing(false)}
              >
                Cancel
              </Button>
            </>
          ) : (
            <>
              {!posted && (
                <Button
                  size="sm"
                  disabled={busy || !hasWords(mine)}
                  onClick={() => post.mutate(mine)}
                >
                  <Check className="mr-1 h-4 w-4" aria-hidden="true" />
                  Post update
                </Button>
              )}
              <Button
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={startEditing}
              >
                Edit
              </Button>
              {!posted && mine.state !== "skipped" && (
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  onClick={() => skip.mutate()}
                >
                  Skip today
                </Button>
              )}
              {!posted && (
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  onClick={() => drafting.mutate(true)}
                  aria-label="Write the draft again"
                  title="Write the draft again"
                >
                  <RefreshCw
                    className={cn(
                      "h-4 w-4",
                      drafting.isPending && "animate-spin",
                    )}
                    aria-hidden="true"
                  />
                </Button>
              )}
            </>
          )}
          <span className="ml-auto text-caption text-muted-foreground">
            {posted
              ? "The team sees this update"
              : "Nothing is posted until you press Post"}
          </span>
        </div>
      </CardContent>
    </Card>
  );
}

/** The team's updates for the day: what each person posted, or where they are. */
function TeamUpdates({ day }: { day: StandupDay }) {
  const { posted, expected } = postedCount(day.team);
  return (
    <aside aria-labelledby="standupTeamHeading" className="min-w-0">
      <div className="mb-1 flex items-baseline justify-between gap-2">
        <h3 id="standupTeamHeading" className="text-body font-semibold">
          Team · {posted} of {expected} posted
        </h3>
        <span className="text-caption text-muted-foreground">
          Drafts stay private
        </span>
      </div>
      <ul className="divide-y divide-border" aria-label="Team updates">
        {day.team.map((p) => (
          <li
            key={p.userId}
            className="flex gap-3 py-3"
            data-testid="standup-person"
          >
            <UserAvatar name={p.name} className="h-8 w-8" decorative />
            <div className="min-w-0 flex-1">
              <p className="flex flex-wrap items-baseline gap-x-2">
                <span className="break-anywhere text-body font-semibold">
                  {p.name}
                </span>
                <span
                  className={cn(
                    "text-caption font-semibold",
                    p.status === "posted" && "text-success-subtle-foreground",
                    p.status === "onLeave" && "text-info-subtle-foreground",
                    (p.status === "notYet" || p.status === "skipped") &&
                      "text-muted-foreground",
                  )}
                >
                  {statusLabel(p)}
                </span>
              </p>
              {p.status === "posted" && p.update ? (
                <details className="group">
                  <summary className="cursor-pointer list-none text-small text-foreground">
                    <span className="break-anywhere">
                      {firstLine(p.update.today || p.update.yesterday)}
                    </span>
                  </summary>
                  <dl className="mt-2 space-y-1 text-small">
                    {PARTS.map((part) => (
                      <div
                        key={part.key}
                        className="grid grid-cols-[72px_minmax(0,1fr)] gap-2"
                      >
                        <dt className="text-muted-foreground">{part.label}</dt>
                        <dd className="whitespace-pre-line break-anywhere">
                          {p.update![part.key] || "Nothing"}
                        </dd>
                      </div>
                    ))}
                  </dl>
                </details>
              ) : (
                <p className="text-small text-muted-foreground">
                  {statusLine(p)}
                </p>
              )}
            </div>
          </li>
        ))}
      </ul>
    </aside>
  );
}
