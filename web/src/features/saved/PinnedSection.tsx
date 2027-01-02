import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type MutableRefObject,
} from "react";
import { Link, useLocation } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
  type DragEndEvent,
} from "@dnd-kit/core";
import {
  SortableContext,
  arrayMove,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from "@dnd-kit/sortable";
import {
  FolderKanban,
  Hash,
  LayoutList,
  MessageSquare,
  Pin,
  PinOff,
  Plus,
  type LucideIcon,
} from "lucide-react";
import { Button, IconButton } from "@teamup/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@teamup/ui/popover";
import { useToast } from "@teamup/ui/use-toast";
import {
  channelsApi,
  pinsApi,
  projectsApi,
  type PinKind,
  type PinnedItem,
} from "@/shared/api/client";
import { apiErrorMessage } from "@/shared/api/errors";
import { cn } from "@/shared/utils/cn";
import { badgeText } from "@/features/chat/useUnreadChats";
import { useSavedViews } from "@/features/tasks/useSavedViews";
import { pinPath } from "./saved";
import { PINS_KEY, usePins } from "./useSaved";

// The same objects every render: new ones make new sensors, which dropped a
// keyboard drag the moment it began.
const POINTER_OPTIONS = { activationConstraint: { distance: 4 } };
// Space picks a pin up and puts it down; Enter stays the link's, and opens it.
const KEYBOARD_OPTIONS = {
  coordinateGetter: sortableKeyboardCoordinates,
  keyboardCodes: {
    start: ["Space"],
    cancel: ["Escape"],
    end: ["Space", "Enter"],
  },
};

interface ChannelRow {
  id: string;
  name?: string;
  type: string;
  unreadCount?: number;
  members?: { userId: string; userName?: string }[];
  displayName?: string;
}

const iconOf = (
  pin: Pick<PinnedItem, "kind" | "channelType">,
): LucideIcon | null => {
  if (pin.kind === "project") return FolderKanban;
  if (pin.kind === "view") return LayoutList;
  if (
    pin.channelType === "dm" ||
    pin.channelType === "self" ||
    pin.kind === "conversation"
  )
    return MessageSquare;
  return null;
};

function PinnedLink({
  pin,
  unread,
  here,
  onUnpin,
  dragged,
}: {
  pin: PinnedItem;
  unread: number;
  here: boolean;
  onUnpin: () => void;
  /** Set while a drag is on, so the click that ends one does not open the pin. */
  dragged: MutableRefObject<boolean>;
}) {
  const {
    attributes,
    listeners,
    setNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({ id: pin.id });
  const style: CSSProperties = {
    transform: transform
      ? `translate3d(0, ${Math.round(transform.y)}px, 0)`
      : undefined,
    transition,
  };
  const Icon = iconOf(pin);
  return (
    <li
      ref={setNodeRef}
      style={style}
      className={cn("group relative", isDragging && "z-10 opacity-80")}
      data-pin={pin.kind}
    >
      <Link
        to={pinPath(pin)}
        // A link is draggable to the browser itself, which would take the drag from the list.
        draggable={false}
        onClickCapture={(e) => {
          if (dragged.current) e.preventDefault();
        }}
        aria-current={here ? "page" : undefined}
        className={cn(
          "flex h-8 items-center gap-2.5 rounded-lg px-2.5 text-small transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
          here
            ? "bg-sidebar-active text-foreground"
            : "text-foreground/80 hover:bg-accent hover:text-foreground",
          unread > 0 ? "font-semibold" : "font-normal",
        )}
        {...attributes}
        {...listeners}
        // The sortable's role would hide that this is a link.
        role="link"
        aria-roledescription="pinned item, drag to reorder"
      >
        <span
          className="flex w-[1.125rem] shrink-0 justify-center text-muted-foreground"
          aria-hidden="true"
        >
          {Icon ? <Icon className="size-4" /> : <Hash className="size-4" />}
        </span>
        <span className="min-w-0 flex-1 truncate">{pin.label}</span>
        {unread > 0 && (
          <span
            className="text-caption font-semibold tabular-nums text-muted-foreground group-hover:invisible"
            aria-label={`${unread} unread`}
          >
            {badgeText(unread)}
          </span>
        )}
      </Link>
      <IconButton
        label={`Unpin ${pin.label}`}
        title="Unpin"
        size="sm"
        onClick={onUnpin}
        className="absolute right-1 top-1 size-6 text-muted-foreground opacity-0 focus-visible:opacity-100 group-hover:opacity-100"
      >
        <PinOff aria-hidden="true" />
      </IconButton>
    </li>
  );
}

/** The "+" beside Pinned: every conversation, project and saved view, each to pin or unpin. */
function PinPicker({ pins }: { pins: PinnedItem[] }) {
  const [open, setOpen] = useState(false);
  const channels = useQuery({
    queryKey: ["channels"],
    queryFn: () => channelsApi.list(),
    enabled: open,
  });
  const projects = useQuery({
    queryKey: ["projects"],
    queryFn: () => projectsApi.list(),
    enabled: open,
  });
  const views = useSavedViews();
  const queryClient = useQueryClient();
  const toast = useToast();

  const choices = useMemo(() => {
    const out: { kind: PinKind; id: string; label: string; group: string }[] =
      [];
    for (const c of (channels.data?.data ?? []) as ChannelRow[]) {
      if (c.type === "dm")
        out.push({
          kind: "conversation",
          id: c.id,
          label: c.displayName || c.name || "Direct message",
          group: "Conversations",
        });
      else if (c.type !== "self")
        out.push({
          kind: "channel",
          id: c.id,
          label: c.name ?? "Channel",
          group: "Channels",
        });
    }
    for (const p of projects.data?.data ?? [])
      out.push({ kind: "project", id: p.id, label: p.name, group: "Projects" });
    for (const v of views.data ?? [])
      out.push({ kind: "view", id: v.id, label: v.name, group: "Saved views" });
    return out;
  }, [channels.data, projects.data, views.data]);

  const toggle = async (kind: PinKind, id: string) => {
    const pin = pins.find((p) => p.kind === kind && p.itemId === id);
    try {
      if (pin) await pinsApi.unpin(pin.id);
      else await pinsApi.pin(kind, id);
    } catch (err) {
      toast.error(
        apiErrorMessage(
          err,
          pin ? "Could not unpin that." : "Could not pin that.",
        ),
      );
    }
    void queryClient.invalidateQueries({ queryKey: PINS_KEY });
  };

  const groups = ["Channels", "Conversations", "Projects", "Saved views"];
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <IconButton
          label="Pin something"
          title="Pin a channel, project or view"
          size="sm"
          className="ml-auto size-[1.375rem] rounded-md text-muted-foreground"
        >
          <Plus aria-hidden="true" />
        </IconButton>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        side="right"
        className="max-h-96 w-64 overflow-y-auto p-1.5"
      >
        {groups.map((g) => {
          const list = choices.filter((c) => c.group === g);
          if (list.length === 0) return null;
          return (
            <div key={g} role="group" aria-label={g} className="pb-1">
              <p className="px-2 pb-1 pt-1.5 text-caption font-semibold text-muted-foreground">
                {g}
              </p>
              {list.map((c) => {
                const pinned = pins.some(
                  (p) => p.kind === c.kind && p.itemId === c.id,
                );
                return (
                  <Button
                    key={`${c.kind}:${c.id}`}
                    variant="ghost"
                    aria-pressed={pinned}
                    onClick={() => void toggle(c.kind, c.id)}
                    className="h-8 w-full justify-start gap-2 rounded-md px-2 text-left text-small font-normal"
                  >
                    <span className="min-w-0 flex-1 truncate">{c.label}</span>
                    {pinned && (
                      <Pin
                        className="size-3.5 text-primary"
                        aria-label="Pinned"
                      />
                    )}
                  </Button>
                );
              })}
            </div>
          );
        })}
        {choices.length === 0 && (
          <p className="px-2 py-3 text-small text-muted-foreground">
            Nothing to pin yet.
          </p>
        )}
      </PopoverContent>
    </Popover>
  );
}

/**
 * Pinned, under the places in the sidebar, as drawn: the person's own short
 * list of conversations, channels, projects and saved views, dragged into the
 * order they like. The same on every device; nobody else sees it.
 */
export function PinnedSection() {
  const pins = usePins();
  const channels = useQuery({
    queryKey: ["channels"],
    queryFn: () => channelsApi.list(),
  });
  const queryClient = useQueryClient();
  const toast = useToast();
  const { pathname, search } = useLocation();
  const dragged = useRef(false);
  const listRef = useRef<HTMLUListElement>(null);
  // The click a mouse drag ends with must not open the pin it dropped. dnd-kit
  // stops that click on the document, before React sees it, but leaves the
  // link's own default in place, so the browser would still follow it: it is
  // cancelled here, on the window, which hears it first.
  useEffect(() => {
    const stop = (e: MouseEvent) => {
      if (dragged.current && listRef.current?.contains(e.target as Node))
        e.preventDefault();
    };
    window.addEventListener("click", stop, true);
    return () => window.removeEventListener("click", stop, true);
  }, []);
  const sensors = useSensors(
    useSensor(PointerSensor, POINTER_OPTIONS),
    useSensor(KeyboardSensor, KEYBOARD_OPTIONS),
  );
  const list = pins.data ?? [];
  const unread = useMemo(() => {
    const m = new Map<string, number>();
    for (const c of (channels.data?.data ?? []) as ChannelRow[])
      m.set(c.id, c.unreadCount ?? 0);
    return m;
  }, [channels.data]);

  const reorder = async ({ active, over }: DragEndEvent) => {
    if (!over || active.id === over.id) return;
    const from = list.findIndex((p) => p.id === active.id);
    const to = list.findIndex((p) => p.id === over.id);
    const next = arrayMove(list, from, to);
    queryClient.setQueryData<PinnedItem[]>(PINS_KEY, next);
    try {
      await pinsApi.reorder(next.map((p) => p.id));
    } catch (err) {
      toast.error(apiErrorMessage(err, "Could not move that pin."));
    }
    void queryClient.invalidateQueries({ queryKey: PINS_KEY });
  };

  const unpin = async (pin: PinnedItem) => {
    queryClient.setQueryData<PinnedItem[]>(PINS_KEY, (old) =>
      old?.filter((p) => p.id !== pin.id),
    );
    try {
      await pinsApi.unpin(pin.id);
    } catch (err) {
      toast.error(apiErrorMessage(err, "Could not unpin that."));
    }
    void queryClient.invalidateQueries({ queryKey: PINS_KEY });
  };

  return (
    <section aria-labelledby="pinned-heading" className="flex flex-col">
      <div className="flex items-center px-2.5 pb-1 pt-4">
        {/* A label, not a heading: every page would carry it beside its own. */}
        <span
          id="pinned-heading"
          className="text-caption font-semibold text-muted-foreground"
        >
          Pinned
        </span>
        <PinPicker pins={list} />
      </div>
      {list.length === 0 ? (
        <p className="px-2.5 py-1 text-caption text-muted-foreground">
          Pin a channel, a project or a view to keep it here.
        </p>
      ) : (
        <DndContext
          sensors={sensors}
          collisionDetection={closestCenter}
          onDragStart={() => (dragged.current = true)}
          onDragCancel={() => setTimeout(() => (dragged.current = false))}
          onDragEnd={(e) => {
            setTimeout(() => (dragged.current = false));
            void reorder(e);
          }}
        >
          <SortableContext
            items={list.map((p) => p.id)}
            strategy={verticalListSortingStrategy}
          >
            <ul
              ref={listRef}
              className="flex flex-col gap-0.5"
              aria-label="Pinned"
            >
              {list.map((pin) => (
                <PinnedLink
                  key={pin.id}
                  pin={pin}
                  unread={
                    pin.kind === "channel" || pin.kind === "conversation"
                      ? (unread.get(pin.itemId) ?? 0)
                      : 0
                  }
                  here={
                    pinPath(pin) === pathname ||
                    pinPath(pin) === pathname + search
                  }
                  onUnpin={() => void unpin(pin)}
                  dragged={dragged}
                />
              ))}
            </ul>
          </SortableContext>
        </DndContext>
      )}
    </section>
  );
}
