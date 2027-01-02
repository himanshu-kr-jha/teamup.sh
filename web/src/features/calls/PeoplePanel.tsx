import { Fragment, createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useIsSpeaking, useLocalParticipant, useParticipants } from '@livekit/components-react';
import type { Participant } from 'livekit-client';
import { Globe, Info, LinkHorizontal, MessageSquare, RotateCcwClock, UserPlus, Users, X } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { cn, formatTime } from '@/shared/utils/cn';
import { PersonAvatar, useJobTitles } from '@/shared/components/UserAvatar';
import { AddPeopleDialog, type AddedRings } from './AddPeople';
import { KnockAnswers, useAnswerKnock, useKnockPrompts, usePeoplePanelOpen } from './KnockCenter';
import { avatarTint } from './controlLook';
import { useHands } from './Hands';
import { isNotetaker } from './notetaker';
import { countPeople, personOf } from './devices';
import { removePrompt, type KnockPrompt } from './knock';
import { StandupUpdateCard } from './standing/StandupUpdateCard';

/**
 * The People panel of a call (the Call board): who is waiting at the door, with
 * Deny and Admit, a way to add people, and everybody in the call with what they
 * are doing. It shares the right-hand column with the chat, as a tab beside it.
 */
/** What the Meeting info tab shows and does; the call frame owns these. */
export interface CallInfo {
  title: string;
  startedAt?: string;
  onCopyLink: () => void;
  onGuests: () => void;
  /** Absent for somebody who may not read the call's log. */
  onLog?: () => void;
}

/** What the right-hand column shows besides the chat, if anything. */
export type PanelView = 'people' | 'info' | null;

interface PeoplePanelValue {
  callId: string;
  view: PanelView;
  setView: (view: PanelView) => void;
  info?: CallInfo;
  /** Who started the call: the Host in the people list. */
  hostId?: string | null;
  open: boolean;
  setOpen: (open: boolean) => void;
  rings: AddedRings;
}

const PeoplePanelContext = createContext<PeoplePanelValue | null>(null);

export function usePeoplePanel(): PeoplePanelValue | null {
  return useContext(PeoplePanelContext);
}

export function PeoplePanelProvider({
  callId,
  hostId,
  rings,
  info,
  children,
}: {
  callId: string;
  hostId?: string | null;
  rings: AddedRings;
  info?: CallInfo;
  children: ReactNode;
}) {
  const [view, setView] = useState<PanelView>(null);
  const open = view === 'people';
  const setOpen = useCallback((next: boolean) => setView(next ? 'people' : null), []);
  const setPanelFor = usePeoplePanelOpen((s) => s.setCallId);
  useEffect(() => {
    setPanelFor(open ? callId : null);
    return () => setPanelFor(null);
  }, [open, callId, setPanelFor]);
  const value = useMemo(() => ({ callId, hostId, view, setView, info, open, setOpen, rings }), [callId, hostId, view, info, open, setOpen, rings]);
  return <PeoplePanelContext.Provider value={value}>{children}</PeoplePanelContext.Provider>;
}

/** The knocks waiting on this call. */
export function useWaiting(callId: string): KnockPrompt[] {
  const prompts = useKnockPrompts((s) => s.prompts);
  return useMemo(() => prompts.filter((p) => p.callId === callId), [prompts, callId]);
}

/** Everybody in the call as people: your laptop and phone are one of you. */
export function usePeopleCount(): number {
  const participants = useParticipants();
  return countPeople(participants.filter((p) => !isNotetaker(p)).map((p) => p.identity));
}

/**
 * The People button: a pill with how many are here, and an amber dot while
 * somebody waits at the door (PhoneCall, CallGrid boards).
 */
export function PeopleButton({ className }: { className?: string }) {
  const panel = usePeoplePanel();
  const people = usePeopleCount();
  const waiting = useWaiting(panel?.callId ?? '').length;
  if (!panel) return null;
  const label = `People, ${people}${waiting ? `, ${waiting} waiting` : ''}`;
  return (
    <Button
      type="button"
      variant="secondary"
      aria-label={label}
      aria-pressed={panel.open}
      title="People"
      data-testid="people-button"
      className={cn(
        'relative h-10 gap-1.5 rounded-full px-3.5 font-semibold shadow-none [&_svg]:size-[18px]',
        panel.open ? 'bg-primary text-primary-foreground hover:bg-primary/90 dark:hover:bg-primary/90' : 'bg-secondary hover:bg-accent dark:hover:bg-accent',
        className
      )}
      onClick={() => panel.setOpen(!panel.open)}
    >
      <Users aria-hidden="true" />
      <span className="tabular-nums">{people}</span>
      {waiting > 0 && <span className="absolute right-1.5 top-1 size-[9px] rounded-full bg-call-waiting" aria-hidden="true" data-testid="people-waiting-dot" />}
    </Button>
  );
}

/**
 * The tabs at the top of the right-hand column: People with how many, Chat with
 * how many are unread, and a close button.
 */
export function CallPanelTabs({
  active,
  chatUnread,
  onChat,
  onClose,
}: {
  active: 'people' | 'chat' | 'info';
  chatUnread: number;
  onChat: () => void;
  onClose: () => void;
}) {
  const panel = usePeoplePanel();
  const people = usePeopleCount();
  const tab = (selected: boolean) =>
    cn(
      'flex h-8 flex-1 items-center justify-center gap-1.5 rounded-lg px-2 shadow-none [&_svg]:size-[18px]',
      selected ? 'bg-call-tab font-semibold text-white hover:bg-call-tab' : 'bg-transparent font-normal text-muted-foreground hover:bg-accent hover:text-foreground'
    );
  return (
    <div className="flex shrink-0 items-center gap-1 border-b border-border p-2.5">
      <div role="tablist" aria-label="Call panel" className="flex min-w-0 flex-1 gap-1">
        <Button
          type="button"
          variant="ghost"
          role="tab"
          aria-selected={active === 'people'}
          aria-label={`People, ${people}`}
          title="People"
          className={tab(active === 'people')}
          onClick={() => panel?.setOpen(true)}
        >
          <Users aria-hidden="true" />
          <span className="tabular-nums">{people}</span>
        </Button>
        <Button
          type="button"
          variant="ghost"
          role="tab"
          aria-selected={active === 'chat'}
          aria-label={chatUnread ? `Chat, ${chatUnread} new` : 'Chat'}
          title="Chat"
          className={tab(active === 'chat')}
          onClick={() => {
            panel?.setOpen(false);
            onChat();
          }}
        >
          <MessageSquare aria-hidden="true" />
          {chatUnread > 0 && <span className="tabular-nums">{chatUnread}</span>}
        </Button>
        {panel?.info && (
          <Button
            type="button"
            variant="ghost"
            role="tab"
            aria-selected={active === 'info'}
            aria-label="Meeting info"
            title="Meeting info"
            className={tab(active === 'info')}
            onClick={() => panel.setView('info')}
          >
            <Info aria-hidden="true" />
          </Button>
        )}
      </div>
      <IconButton
        label={active === 'chat' ? 'Close the chat' : active === 'info' ? 'Close the meeting info' : 'Close the people list'}
        size="sm"
        className="size-8 shrink-0 text-muted-foreground hover:text-foreground"
        onClick={onClose}
      >
        <X aria-hidden="true" />
      </IconButton>
    </div>
  );
}

/** The Meeting info tab: the call's name, when it started, its link, its guests and its log. */
export function MeetingInfoPanel({ chatUnread, onChat }: { chatUnread: number; onChat: () => void }) {
  const panel = usePeoplePanel();
  if (!panel?.info) return null;
  return (
    <aside aria-label="Meeting info" className={SIDE_PANEL_CLASS} data-testid="meeting-info">
      <CallPanelTabs active="info" chatUnread={chatUnread} onChat={onChat} onClose={() => panel.setView(null)} />
      <div className="min-h-0 flex-1 overflow-y-auto p-3.5">
        <MeetingInfo {...panel.info} />
      </div>
    </aside>
  );
}

export function MeetingInfo({ title, startedAt, onCopyLink, onGuests, onLog }: CallInfo) {
  const action = 'h-9 w-full justify-start gap-2 rounded-lg border-input bg-transparent font-medium text-call-soft hover:bg-accent [&_svg]:size-4';
  return (
    <div className="flex flex-col gap-3.5 text-small">
      <div>
        <h3 className="break-anywhere text-body font-semibold">{title}</h3>
        {startedAt && <p className="text-caption text-muted-foreground">Started at {formatTime(startedAt)}</p>}
      </div>
      <div className="flex flex-col gap-2">
        <Button type="button" variant="outline" className={action} onClick={onCopyLink}>
          <LinkHorizontal aria-hidden="true" />
          Copy the link to this call
        </Button>
        <Button type="button" variant="outline" className={action} onClick={onGuests}>
          <Globe aria-hidden="true" />
          Guests from outside the organization
        </Button>
        {onLog && (
          <Button type="button" variant="outline" className={action} onClick={onLog}>
            <RotateCcwClock aria-hidden="true" />
            Show the call log
          </Button>
        )}
      </div>
    </div>
  );
}

/** The column itself: on a laptop beside the people, on anything narrower over them. */
export const SIDE_PANEL_CLASS =
  'absolute inset-0 z-20 flex flex-col overflow-hidden bg-background text-foreground lg:static lg:z-auto lg:my-0 lg:ml-3 lg:mr-4 lg:w-[340px] lg:shrink-0 lg:rounded-[14px] lg:bg-card';

export function PeoplePanel({ chatUnread, onChat }: { chatUnread: number; onChat: () => void }) {
  const panel = usePeoplePanel();
  const waiting = useWaiting(panel?.callId ?? '');
  const participants = useParticipants();
  const [adding, setAdding] = useState(false);
  if (!panel) return null;
  return (
    <aside aria-label="People" className={SIDE_PANEL_CLASS} data-testid="people-panel">
      <CallPanelTabs active="people" chatUnread={chatUnread} onChat={onChat} onClose={() => panel.setOpen(false)} />
      <div className="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto p-3.5">
        {waiting.length > 0 && (
          <section aria-label="Waiting to join" className="rounded-xl bg-call-raised p-3" data-testid="people-waiting">
            <h3 className="mb-2 text-caption font-semibold text-muted-foreground">Waiting to join</h3>
            <ul className="flex flex-col gap-2.5">
              {waiting.map((prompt) => (
                <WaitingRow key={prompt.requestId} prompt={prompt} />
              ))}
            </ul>
          </section>
        )}
        <Button
          type="button"
          variant="outline"
          className="h-9 shrink-0 gap-2 rounded-lg border-input bg-transparent font-medium text-call-soft hover:bg-accent [&_svg]:size-4"
          onClick={() => setAdding(true)}
        >
          <UserPlus aria-hidden="true" />
          Add people or invite a guest
        </Button>
        <h3 className="text-caption font-semibold text-muted-foreground">In the call</h3>
        <ul className="flex flex-col gap-3" data-testid="people-in-call">
          {participants.map((p) => (
            <Fragment key={p.identity}>
              <PersonRow participant={p} hostId={panel.hostId} />
              {/* What they posted for today's stand-up, if this call is one (Idea 14). */}
              <StandupUpdateCard callId={panel.callId} identity={p.identity} identities={participants.map((x) => x.identity)} />
            </Fragment>
          ))}
        </ul>
      </div>
      <AddPeopleDialog open={adding} onOpenChange={setAdding} rings={panel.rings} />
    </aside>
  );
}

function WaitingRow({ prompt }: { prompt: KnockPrompt }) {
  const setPrompts = useKnockPrompts((s) => s.set);
  const { answering, answer } = useAnswerKnock(prompt, () => setPrompts((all) => removePrompt(all, prompt.requestId)));
  // Who they are at the company under their name, as the board has a guest's email there.
  const jobTitle = useJobTitles()(prompt.userId);
  return (
    <li className="flex items-center gap-2.5 text-small">
      <Face name={prompt.userName} userId={prompt.userId} />
      <span className="min-w-0 flex-1 leading-tight">
        <span className="block truncate">{prompt.userName}</span>
        <span className="block truncate text-caption text-muted-foreground">{jobTitle ? `${jobTitle} \u00b7 asks to join` : 'Asks to join'}</span>
      </span>
      <KnockAnswers name={prompt.userName} answering={answering} onAnswer={answer} size="sm" />
    </li>
  );
}

function Face({ name, userId }: { name: string; userId?: string | null }) {
  return (
    <span className="contents" style={{ '--tint': avatarTint(name) } as React.CSSProperties}>
      <PersonAvatar userId={userId} name={name} className="size-8 shrink-0" fallbackClassName="bg-[var(--tint)] text-caption font-semibold text-call-ink" decorative />
    </span>
  );
}

/** The line under a name in the people list: what they are doing, else who they are. */
export function personNote(p: {
  notetaker: boolean;
  presenting: boolean;
  hand: boolean;
  host: boolean;
  guest: boolean;
  jobTitle?: string | null;
}): string {
  if (p.notetaker) return 'Writing the minutes';
  if (p.presenting) return 'Presenting';
  if (p.hand) return 'Hand raised';
  if (p.host) return 'Host';
  if (p.guest) return 'Guest';
  return p.jobTitle ?? '';
}

function PersonRow({ participant, hostId }: { participant: Participant; hostId?: string | null }) {
  const { localParticipant } = useLocalParticipant();
  const speaking = useIsSpeaking(participant);
  const hands = useHands();
  const jobTitleOf = useJobTitles();
  const name = participant.name || participant.identity;
  const you = participant.identity === localParticipant.identity;
  const guest = participant.identity.startsWith('guest-');
  const notes = isNotetaker(participant);
  const person = personOf(participant.identity);
  const hand = hands?.queue.some((h) => h.device === participant.identity);
  const note = personNote({
    notetaker: notes,
    presenting: participant.isScreenShareEnabled,
    hand: !!hand,
    host: !guest && !notes && !!hostId && person === hostId,
    guest,
    jobTitle: jobTitleOf(person),
  });
  const mic = notes ? '' : !participant.isMicrophoneEnabled ? 'Muted' : speaking ? 'Speaking' : '';
  return (
    <li className="flex items-center gap-2.5 text-small" data-testid="people-row" data-identity={participant.identity}>
      <Face name={name} userId={guest || notes ? null : person} />
      <span className="min-w-0 flex-1 leading-tight">
        <span className="block truncate">
          {name}
          {you && ' (you)'}
        </span>
        {note && <span className="block truncate text-caption text-muted-foreground">{note}</span>}
      </span>
      {mic && <span className="shrink-0 text-caption text-muted-foreground">{mic}</span>}
    </li>
  );
}
