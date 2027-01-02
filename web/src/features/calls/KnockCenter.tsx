import { useCallback, useEffect, useRef, useState, type SetStateAction } from 'react';
import { create } from 'zustand';
import { useLocation } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Check, DoorOpen, LoaderCircle, X } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { callsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useChime } from '@/shared/hooks/useChime';
import { cn } from '@/shared/utils/cn';
import { useDesktopNotifications } from '@/shared/hooks/useDesktopNotifications';
import { useToast } from '@teamup/ui/use-toast';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { useActiveCall } from './ActiveCallProvider';
import { addPrompt, removePrompt, removePromptsForCall, type KnockPrompt } from './knock';
import { callName } from './callTitle';
import { CALL_SURFACE } from './controlLook';

/**
 * Somebody who followed a link to a private call and is waiting at the door.
 *
 * Mounted above the router and drawn over everything, the call window included,
 * because a member has to be able to answer wherever they are. With nobody in the
 * call the frame reaches the organizer and invited people, who may not be in it
 * either (decision 32).
 */
/**
 * Who is at the door, shared with the call's People panel, which lists them
 * under "Waiting to join" (the Call board).
 */
export const useKnockPrompts = create<{ prompts: KnockPrompt[]; set: (next: SetStateAction<KnockPrompt[]>) => void }>((set) => ({
  prompts: [],
  set: (next) => set((state) => ({ prompts: typeof next === 'function' ? next(state.prompts) : next })),
}));

/** The People panel is open over this call, so its knocks are answered there rather than over the call. */
export const usePeoplePanelOpen = create<{ callId: string | null; setCallId: (callId: string | null) => void }>((set) => ({
  callId: null,
  setCallId: (callId) => set({ callId }),
}));

export function KnockCenter() {
  const { on, state } = useWebSocket();
  const { activeCall, watchedDoor } = useActiveCall();
  const { pathname } = useLocation();
  const { knock: chime } = useChime();
  const { notify } = useDesktopNotifications();
  const prompts = useKnockPrompts((s) => s.prompts);
  const setPrompts = useKnockPrompts((s) => s.set);
  const panelFor = usePeoplePanelOpen((s) => s.callId);
  // Sounds once per request, however many ways it reaches this tab.
  const heard = useRef(new Set<string>());

  const announce = useCallback(
    (prompt: KnockPrompt) => {
      setPrompts((current) => addPrompt(current, prompt));
      if (heard.current.has(prompt.requestId)) return;
      heard.current.add(prompt.requestId);
      chime();
      if (document.visibilityState !== 'visible') {
        notify({
          title: `${prompt.userName} asks to join`,
          body: 'Open TeamUp to let them in.',
          tag: `knock-${prompt.requestId}`,
          url: `/calls/${prompt.callId}`,
          // With nobody in the call, the server pushes the knock as well.
          alsoPushed: prompt.connected === false,
        });
      }
    },
    [chime, notify, setPrompts]
  );

  useEffect(() => {
    const stops = [
      on('call.knock', (msg) => {
        const p = msg.payload as KnockPrompt;
        if (p?.requestId && p.callId) announce(p);
      }),
      on('call.knock.resolved', (msg) => {
        const p = msg.payload as { requestId?: string };
        if (p?.requestId) setPrompts((current) => removePrompt(current, p.requestId!));
      }),
      on('call.ended', (msg) => {
        const p = msg.payload as { callId?: string; reason?: string };
        // Somebody declining does not end the call for the rest.
        if (!p?.callId || p.reason === 'declined' || p.reason === 'no_answer') return;
        setPrompts((current) => removePromptsForCall(current, p.callId!));
      }),
    ];
    return () => stops.forEach((stop) => stop());
  }, [on, announce, setPrompts]);

  // A knock that came before you did, or while the socket was down, is still
  // waiting. Whoever is in the call is who it is waiting on, and so is a member who
  // came from the notification to a meeting that has not started.
  const inCall = activeCall?.standing ? undefined : activeCall?.callId;
  const callId = inCall ?? watchedDoor ?? undefined;
  useEffect(() => {
    if (!callId || state !== 'ready') return;
    let stale = false;
    callsApi
      .requests(callId)
      .then((res) => {
        if (stale) return;
        res.data
          .filter((r) => r.status === 'pending')
          .forEach((r) =>
            announce({ callId, requestId: r.id, userId: r.userId, userName: r.userName, connected: !!inCall })
          );
      })
      .catch(() => {
        // Nothing to answer that can be seen right now. A new knock still arrives.
      });
    return () => {
      stale = true;
    };
  }, [callId, inCall, state, announce]);

  const dismiss = useCallback((requestId: string) => {
    setPrompts((current) => removePrompt(current, requestId));
  }, [setPrompts]);

  // Below the call's title bar when it fills the screen: leaving has to stay in reach.
  const overCall = !!activeCall && pathname === `/calls/${activeCall.callId}`;
  // The People panel lists its own call's knocks; only other calls' come up here then.
  const shown = prompts.filter((p) => !(overCall && panelFor === p.callId));
  if (shown.length === 0) return null;

  return (
    // pointer-events-auto because an open dialog turns pointer events off on the
    // whole page, and somebody at the door must not have to wait for it to close.
    <div
      className={cn(
        'pointer-events-auto fixed left-1/2 z-[60] w-[min(26rem,calc(100vw-1rem))] -translate-x-1/2 space-y-2',
        overCall ? 'top-[72px] w-[min(26rem,calc(100vw-1.5rem))]' : 'top-2'
      )}
      aria-live="assertive"
    >
      {shown.slice(0, 3).map((prompt) =>
        overCall && prompt.callId === activeCall?.callId ? (
          <DoorBanner key={prompt.requestId} prompt={prompt} onDone={() => dismiss(prompt.requestId)} />
        ) : (
          <PromptCard key={prompt.requestId} prompt={prompt} onDone={() => dismiss(prompt.requestId)} />
        )
      )}
      {shown.length > 3 && (
        <p className="rounded-md border border-border bg-card px-3 py-1.5 text-center text-xs text-muted-foreground shadow">
          {shown.length - 3} more waiting
        </p>
      )}
    </div>
  );
}

/** Letting somebody in or turning them away, once, with what to say if it was answered already. */
export function useAnswerKnock(prompt: KnockPrompt, onDone: () => void) {
  const toast = useToast();
  const [answering, setAnswering] = useState<'admit' | 'deny' | null>(null);
  const answer = async (how: 'admit' | 'deny') => {
    setAnswering(how);
    try {
      await (how === 'admit' ? callsApi.admit : callsApi.deny)(prompt.callId, prompt.requestId);
      onDone();
    } catch (err) {
      const status = (err as { response?: { status?: number } })?.response?.status;
      if (status === 409 || status === 403 || status === 404) {
        toast.toast(`${prompt.userName} has already been answered.`);
        onDone();
      } else {
        toast.error(apiErrorMessage(err, 'Could not answer. Try again.'));
        setAnswering(null);
      }
    }
  };
  return { answering, answer };
}

/**
 * Somebody at the door of the call you are looking at: one dark row under its
 * title bar, "Ravi Verma wants to join", with Deny and Admit (the PhoneCall board).
 */
function DoorBanner({ prompt, onDone }: { prompt: KnockPrompt; onDone: () => void }) {
  const { answering, answer } = useAnswerKnock(prompt, onDone);
  return (
    <div
      role="group"
      aria-label={`${prompt.userName} asks to join`}
      className={cn(CALL_SURFACE, 'flex items-center gap-2.5 rounded-[14px] bg-call-raised py-2.5 pl-3.5 pr-2.5 text-foreground shadow-dialog')}
    >
      <span className="min-w-0 flex-1 break-anywhere text-small">
        <b className="font-semibold">{prompt.userName}</b> wants to join
      </span>
      <KnockAnswers name={prompt.userName} answering={answering} onAnswer={answer} size="lg" />
    </div>
  );
}

/** Deny and Admit as two square icon buttons, outlined and Pine (the Call boards). */
export function KnockAnswers({
  name,
  answering,
  onAnswer,
  size,
}: {
  name: string;
  answering: 'admit' | 'deny' | null;
  onAnswer: (how: 'admit' | 'deny') => void;
  size: 'sm' | 'lg';
}) {
  const box = size === 'lg' ? 'size-9 rounded-[10px]' : 'size-[30px] rounded-lg';
  return (
    <>
      <Button
        type="button"
        variant="ghost"
        className={cn(box, 'shrink-0 border border-input p-0 text-call-soft hover:bg-accent [&_svg]:size-[18px]')}
        disabled={!!answering}
        aria-label={`Deny ${name}`}
        title="Deny"
        onClick={() => onAnswer('deny')}
      >
        {answering === 'deny' ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <X aria-hidden="true" />}
      </Button>
      <Button
        type="button"
        className={cn(box, 'shrink-0 p-0 [&_svg]:size-[18px]')}
        disabled={!!answering}
        aria-label={`Admit ${name}`}
        title="Admit"
        onClick={() => onAnswer('admit')}
      >
        {answering === 'admit' ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
      </Button>
    </>
  );
}

function PromptCard({ prompt, onDone }: { prompt: KnockPrompt; onDone: () => void }) {
  const { answering, answer } = useAnswerKnock(prompt, onDone);

  const { data } = useQuery({
    queryKey: ['call', prompt.callId],
    queryFn: () => callsApi.get(prompt.callId).then((res) => res.data),
    staleTime: 60_000,
    retry: false,
  });
  // What you call the call, from the server; quoted, as it may be "Call with Bob".
  const name = data ? callName(data, '') : '';

  return (
    <div role="group" aria-label={`${prompt.userName} asks to join`} className="rounded-lg border border-border bg-card p-3 text-card-foreground shadow-2xl">
      <div className="flex items-start gap-3">
        <DoorOpen className="mt-0.5 h-5 w-5 shrink-0 text-primary" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <p className="break-anywhere text-sm font-medium">
            {prompt.userName} asks to join {name ? `\u201c${name}\u201d` : 'this call'}
          </p>
          {!prompt.connected && (
            <p className="text-xs text-muted-foreground">Nobody is in the call right now. You can answer from here.</p>
          )}
        </div>
      </div>
      <div className="mt-2 flex justify-end gap-2">
        <Button
          size="sm"
          variant="outline"
          disabled={!!answering}
          aria-label={`Deny ${prompt.userName}`}
          onClick={() => answer('deny')}
        >
          {answering === 'deny' ? <LoaderCircle className="mr-1 h-4 w-4 animate-spin" /> : <X className="mr-1 h-4 w-4" aria-hidden="true" />}
          Deny
        </Button>
        <Button size="sm" disabled={!!answering} aria-label={`Admit ${prompt.userName}`} onClick={() => answer('admit')}>
          {answering === 'admit' ? <LoaderCircle className="mr-1 h-4 w-4 animate-spin" /> : <Check className="mr-1 h-4 w-4" aria-hidden="true" />}
          Admit
        </Button>
      </div>
    </div>
  );
}
