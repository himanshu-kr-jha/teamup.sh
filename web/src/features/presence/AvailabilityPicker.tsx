import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { FormDialog } from '@/shared/components/FormDialog';
import { Link } from 'react-router-dom';
import { localToday, presenceApi } from '@/shared/api/client';
import { addDays } from '@/features/leave/leave';
import { useLeaveTypes } from '@/features/leave/LeavePage';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { PresenceDot } from './PresenceDot';
import { useRefreshPresence, type PresenceStatus } from './usePresence';
import { useAuthStore } from '@/shared/store/authStore';

/** What somebody can choose. Being in a call, and being signed out, are
 *  observed rather than chosen — both surface through the states below. */
const choices: { value: PresenceStatus; label: string; hint: string }[] = [
  { value: 'available', label: 'Available', hint: 'Around and happy to be interrupted' },
  { value: 'busy', label: 'Busy', hint: 'Head down, or in a call. Interrupt only if it matters' },
  { value: 'away', label: 'Away', hint: 'Not at the desk, which is also how you appear when signed out' },
  { value: 'on_leave', label: 'On leave', hint: 'Off for a day or more' },
];

/**
 * Setting your own availability, and saying something about it.
 *
 * The note is what makes leave useful to anybody else: "back on the 14th" tells
 * a colleague whether to wait or to ask somebody else.
 */
export function AvailabilityPicker({
  open,
  onOpenChange,
  current,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  current?: { status: PresenceStatus; note?: string; until?: string };
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const user = useAuthStore((s) => s.user);
  const refreshPresence = useRefreshPresence();
  const [status, setStatus] = useState<PresenceStatus>(current?.status ?? 'available');
  const [note, setNote] = useState(current?.note ?? '');
  const [until, setUntil] = useState(current?.until?.slice(0, 10) ?? '');
  const [leaveType, setLeaveType] = useState('');
  const { data: typeData } = useLeaveTypes();
  const types = (typeData?.types ?? []).filter((t) => !t.archived);

  const needsDates = status === 'on_leave';
  // Choosing on leave asks for leave from today, which, once the organization
  // has leave types, is of one of them. Already on leave, nothing new is asked.
  const asksForLeave = needsDates && current?.status !== 'on_leave';
  const needsType = asksForLeave && types.length > 0;

  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title="Your availability"
      description="What colleagues see beside your name."
      submitLabel="Save"
      disabledReason={needsType && !leaveType ? 'Pick a type of leave.' : undefined}
      onSubmit={async () => {
        await presenceApi.setAvailability({
          status,
          note: note.trim() || undefined,
          // Only leave has an end worth recording.
          until: needsDates && until ? new Date(until).toISOString() : null,
          leaveTypeId: needsType ? leaveType : undefined,
        });
        // The server announces it to whoever shows you; your own dot need not wait for that.
        refreshPresence(user?.id ? [user.id] : undefined);
        queryClient.invalidateQueries({ queryKey: ['leave'] });
        toast.success('Availability updated.');
      }}
    >
      <div className="space-y-1">
        {choices.map((choice) => (
          <button
            key={choice.value}
            type="button"
            onClick={() => setStatus(choice.value)}
            className={cn(
              'flex w-full items-start gap-3 rounded-md border p-2.5 text-left transition-colors',
              status === choice.value
                ? 'border-primary bg-primary/5'
                : 'border-transparent hover:bg-accent'
            )}
          >
            <PresenceDot status={choice.value} className="mt-1 shrink-0" />
            <span className="min-w-0">
              <span className="block text-sm font-medium">{choice.label}</span>
              <span className="block text-xs text-muted-foreground">{choice.hint}</span>
            </span>
          </button>
        ))}
      </div>

      <div className="space-y-2">
        <Label htmlFor="availabilityNote">
          Note <span className="font-normal text-muted-foreground">(optional)</span>
        </Label>
        <Input
          id="availabilityNote"
          value={note}
          maxLength={200}
          onChange={(e) => setNote(e.target.value)}
          placeholder={
            status === 'on_leave'
              ? 'Back on the 14th, ask Priya for anything urgent'
              : status === 'busy'
                ? 'Heads down until lunch'
                : 'Anything colleagues should know'
          }
        />
      </div>

      {needsType && (
        <div className="space-y-2">
          <Label htmlFor="availabilityLeaveType">Type of leave</Label>
          <Select value={leaveType} onValueChange={setLeaveType}>
            <SelectTrigger id="availabilityLeaveType">
              <SelectValue placeholder="Pick a type, such as Sick" />
            </SelectTrigger>
            <SelectContent>
              {types.map((t) => (
                <SelectItem key={t.id} value={t.id}>
                  {t.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {needsDates && (
        <div className="space-y-2">
          <Label htmlFor="availabilityUntil">
            Back on <span className="font-normal text-muted-foreground">(optional)</span>
          </Label>
          <Input
            id="availabilityUntil"
            type="date"
            value={until}
            min={addDays(localToday(), 1)}
            onChange={(e) => setUntil(e.target.value)}
          />
          <p className="text-xs text-muted-foreground">
            {asksForLeave
              ? 'This asks for leave from today, and your manager can approve it afterwards. Until then it shows as Leave asked, and stand-ups do not count you absent.'
              : 'A new return date moves the end of your leave.'}{' '}
            To plan other days or half days, use{' '}
            <Link to="/leave" className="font-medium text-primary underline-offset-2 hover:underline" onClick={() => onOpenChange(false)}>
              Leave
            </Link>
            .
          </p>
        </div>
      )}
    </FormDialog>
  );
}

/** The button that opens it, showing where you currently stand. */
export function AvailabilityButton({
  current,
}: {
  current?: { status: PresenceStatus; note?: string; until?: string };
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button
        variant="ghost"
        size="sm"
        className="h-8 gap-2"
        onClick={() => setOpen(true)}
        aria-label="Set your availability"
      >
        <PresenceDot status={current?.status ?? 'available'} note={current?.note} />
        {/* The dot carries the meaning; the word is only there when there is
            room for it. */}
        <span className="hidden text-xs text-muted-foreground sm:inline">Availability</span>
      </Button>
      {/* Remounted each time so it opens showing where you actually are. */}
      {open && <AvailabilityPicker open={open} onOpenChange={setOpen} current={current} />}
    </>
  );
}
