import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useLocalParticipant, useRoomContext } from '@livekit/components-react';
import { RoomEvent, type RemoteParticipant } from 'livekit-client';
import { Smile } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@teamup/ui/popover';
import { useToast } from '@teamup/ui/use-toast';
import { callsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { controlClass } from './controlLook';
import { personOf } from './devices';
import { REACTIONS, REACTION_SHOWN_MS, addFloating, liveFloating, mutedNotice, reactionFromPacket, type Floating } from './roomControls';

/**
 * Reactions in a call, and what the room hears when the host mutes everyone
 * (internal/calls/room_controls.go). A reaction goes through the server, which
 * checks who sent it and how often, and comes back to everybody, the sender too,
 * on a LiveKit topic; it floats over the sender's tile for a few seconds.
 */
interface ReactionsValue {
  callId: string;
  floating: Floating[];
  send: (emoji: string) => Promise<void>;
}

const ReactionsContext = createContext<ReactionsValue | null>(null);

export function useReactions(): ReactionsValue | null {
  return useContext(ReactionsContext);
}

export function ReactionsProvider({ callId, children }: { callId: string; children: ReactNode }) {
  const room = useRoomContext();
  const { localParticipant } = useLocalParticipant();
  const toast = useToast();
  const [floating, setFloating] = useState<Floating[]>([]);
  const me = personOf(localParticipant.identity);

  useEffect(() => {
    const onData = (payload: Uint8Array, from?: RemoteParticipant, _kind?: unknown, topic?: string) => {
      const r = reactionFromPacket(payload, from, topic);
      if (r) {
        setFloating((list) => addFloating(list, r, Date.now()));
        return;
      }
      const muted = mutedNotice(payload, from, topic, me);
      if (muted) toast.toast(muted);
    };
    room.on(RoomEvent.DataReceived, onData);
    return () => {
      room.off(RoomEvent.DataReceived, onData);
    };
  }, [room, me, toast]);

  // Gone when their time is up, so the list never grows.
  useEffect(() => {
    if (floating.length === 0) return;
    const next = Math.min(...floating.map((f) => f.at)) + REACTION_SHOWN_MS + 50 - Date.now();
    const t = setTimeout(() => setFloating((list) => liveFloating(list, Date.now())), Math.max(50, next));
    return () => clearTimeout(t);
  }, [floating]);

  const send = useCallback(
    async (emoji: string) => {
      try {
        await callsApi.react(callId, emoji);
      } catch (err) {
        toast.error(apiErrorMessage(err, 'Could not send that reaction.'));
      }
    },
    [callId, toast]
  );

  const value = useMemo(() => ({ callId, floating, send }), [callId, floating, send]);
  return <ReactionsContext.Provider value={value}>{children}</ReactionsContext.Provider>;
}

/** The smiley in the control bar (the Call board), opening the six reactions. */
export function ReactionButton({ className }: { className?: string }) {
  const reactions = useReactions();
  const [open, setOpen] = useState(false);
  if (!reactions) return null;
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="secondary"
          className={cn(controlClass('normal'), className)}
          aria-label="React"
          title="React"
          aria-expanded={open}
          data-testid="reaction-button"
        >
          <Smile aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      <PopoverContent side="top" sideOffset={10} className="w-auto rounded-full p-1.5" aria-label="Reactions">
        <div role="group" aria-label="Reactions" className="flex gap-1">
          {REACTIONS.map((emoji) => (
            <Button
              key={emoji}
              type="button"
              variant="ghost"
              className="size-10 rounded-full p-0 text-page leading-none"
              aria-label={`React ${emoji}`}
              data-testid="reaction-choice"
              onClick={() => void reactions.send(emoji)}
            >
              {emoji}
            </Button>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** The reactions rising over one tile: the person's, from any of their devices. */
export function TileReactions({ identity, small }: { identity: string; small?: boolean }) {
  const reactions = useReactions();
  const person = personOf(identity);
  const mine = reactions?.floating.filter((f) => f.userId === person) ?? [];
  if (mine.length === 0) return null;
  return (
    <span className="pointer-events-none absolute inset-x-0 bottom-2 z-[2] h-0" aria-live="polite" data-testid="tile-reactions">
      {mine.map((f) => (
        <span
          key={f.key}
          className={cn(
            'absolute bottom-0 animate-reaction-rise leading-none drop-shadow motion-reduce:animate-none',
            small ? 'text-page' : 'text-title'
          )}
          style={{ left: `${15 + f.drift * 60}%` }}
          role="img"
          aria-label={`${f.name || 'Somebody'} reacted ${f.emoji}`}
          data-testid="floating-reaction"
        >
          {f.emoji}
        </span>
      ))}
    </span>
  );
}
