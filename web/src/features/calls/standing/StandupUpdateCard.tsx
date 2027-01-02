import { useQuery } from "@tanstack/react-query";
import { standupApi, type StandupUpdate } from "@/shared/api/client";
import { useAuthStore } from "@/shared/store/authStore";
import {
  callStandupsKey,
  firstLine,
  nothingBlocked,
  useStandupLive,
} from "./standupUpdates";

/**
 * What somebody posted for today's stand-up, as a small card under them in the
 * call's People panel (Idea 14). Nothing for a call that is not a stand-up, or
 * for somebody who has not posted: a draft is never shown here. Every card in
 * a call shares one request.
 */
export function StandupUpdateCard({
  callId,
  userId,
}: {
  callId: string;
  userId: string | null | undefined;
}) {
  const updates = useCallStandups(callId);
  const update = userId ? updates.find((u) => u.userId === userId) : undefined;
  if (!update) return null;
  return <StandupUpdateCardView update={update} />;
}

export function StandupUpdateCardView({ update }: { update: StandupUpdate }) {
  const rows = [
    { label: "Yesterday", text: firstLine(update.yesterday) },
    { label: "Today", text: firstLine(update.today) },
  ].filter((r) => r.text);
  const blocked = !nothingBlocked(update.blocked)
    ? firstLine(update.blocked)
    : "";
  return (
    <li
      className="ml-[42px] list-none rounded-lg bg-call-raised px-2.5 py-2 text-caption leading-snug"
      data-testid="standup-card"
      aria-label={`${update.name ?? "Their"} stand-up update`}
    >
      {rows.map((r) => (
        <p key={r.label} className="break-anywhere">
          <span className="font-semibold text-muted-foreground">
            {r.label}{" "}
          </span>
          {r.text}
        </p>
      ))}
      {blocked && (
        <p className="break-anywhere">
          <span className="font-semibold text-destructive-subtle-foreground">
            Blocked{" "}
          </span>
          {blocked}
        </p>
      )}
    </li>
  );
}

function useCallStandups(callId: string): StandupUpdate[] {
  useStandupLive(undefined, callId);
  // A guest has no account, and no stand-up.
  const signedIn = useAuthStore((s) => s.isAuthenticated);
  const { data } = useQuery({
    queryKey: callStandupsKey(callId),
    queryFn: () => standupApi.forCall(callId),
    enabled: !!callId && signedIn,
    staleTime: 60_000,
  });
  return data ?? [];
}
