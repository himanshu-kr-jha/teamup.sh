import { Holidays, LeaveBoard } from '@/features/leave/LeavePage';
import { localToday } from '@/shared/api/client';
import { AllBalances, LeaveTypes, PersonAllowance, WorkingDays } from './LeaveSettings';

/**
 * The organization's leave types, working days, holidays and allowances, and
 * everybody's leave, for whoever runs the organization or approves leave. Each
 * person's own leave is under Leave, from their profile menu.
 */
export function OrganizationLeave({
  keepsHolidays,
  keepsTypes,
  keepsAllowances,
  readsEverybody,
}: {
  keepsHolidays: boolean;
  keepsTypes: boolean;
  keepsAllowances: boolean;
  readsEverybody: boolean;
}) {
  const today = localToday();
  return (
    <div className="mx-auto max-w-3xl space-y-8">
      {keepsTypes && <LeaveTypes />}
      {keepsTypes && <WorkingDays />}
      <Holidays today={today} keeps={keepsHolidays} />
      {keepsAllowances && <PersonAllowance />}
      {keepsAllowances && <AllBalances />}
      {readsEverybody && (
        <section aria-label="Everybody's leave" className="space-y-3">
          <div>
            <h2 className="text-sm font-semibold">Everybody&rsquo;s leave</h2>
            <p className="text-sm text-muted-foreground">
              Add or correct leave for anybody. Leave you add is approved at once. They are told when somebody else
              changes theirs, and every change is kept.
            </p>
          </div>
          <LeaveBoard />
        </section>
      )}
    </div>
  );
}
