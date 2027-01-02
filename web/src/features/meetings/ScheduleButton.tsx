import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Plus } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { orgApi } from '@/shared/api/client';
import { ScheduleDialog } from '@/features/calendar/ScheduleDialog';
import { defaultSlot } from '@/features/calendar/layout';

/**
 * Schedule a meeting, the main button of the Past calls and Notes tabs. The
 * calendar's own Create button does the same from there.
 */
export function ScheduleButton() {
  const [slot, setSlot] = useState<{ start: Date; end: Date } | null>(null);
  const { data: usersResponse } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers(), enabled: !!slot });
  const people = useMemo(
    () =>
      [...((usersResponse?.data ?? []) as { id: string; name: string }[])].sort((a, b) => (a.name ?? '').localeCompare(b.name ?? '')),
    [usersResponse]
  );
  const open = () => setSlot(defaultSlot(new Date()));
  return (
    <>
      <Button className="hidden sm:inline-flex" onClick={open}>
        <Plus aria-hidden="true" />
        Schedule
      </Button>
      <IconButton label="Schedule" variant="default" className="rounded-full sm:hidden" onClick={open}>
        <Plus aria-hidden="true" />
      </IconButton>
      <ScheduleDialog
        open={!!slot}
        item={null}
        slot={slot}
        people={people}
        startWith={[]}
        onOpenChange={(next) => !next && setSlot(null)}
      />
    </>
  );
}
