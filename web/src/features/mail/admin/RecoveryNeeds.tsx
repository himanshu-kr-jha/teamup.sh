import { Link } from 'react-router-dom';
import { useAuthStore } from '@/shared/store/authStore';

const OWNER_PREFIX = 'a personal email for the owner outside ';
const PERSON_PREFIX = 'a recovery email outside TeamUp Mail for ';

/**
 * Who needs a recovery email outside TeamUp Mail before mailboxes go on
 * (stage 9, and the owner's decision of 27 December 2026), each with where
 * to fix it: the owner under Settings, anybody else with Recovery email on
 * their row under Members, or themselves under Settings.
 */
export function RecoveryNeeds({ needs }: { needs: string[] }) {
  const user = useAuthStore((s) => s.user);
  const viewerIsOwner = !!user?.roles?.includes('owner');
  return (
    <div
      data-testid="recovery-needs"
      className="space-y-1 rounded-lg border border-warning/25 bg-warning-subtle px-3 py-2 text-small text-warning-subtle-foreground"
    >
      <p>Password reset links go to each person's email, so these need one outside TeamUp Mail first:</p>
      <ul className="list-disc space-y-1 pl-5">
        {needs.map((need) => {
          if (need.startsWith(OWNER_PREFIX)) {
            return (
              <li key={need} data-testid="recovery-need-owner">
                {viewerIsOwner ? 'You, the owner: ' : 'The owner: '}
                {viewerIsOwner ? (
                  <>
                    use Change email under{' '}
                    <Link to="/settings" className="font-medium underline underline-offset-2">
                      Settings, Profile
                    </Link>
                    .
                  </>
                ) : (
                  'ask them to use Change email under Settings, Profile.'
                )}
              </li>
            );
          }
          const name = need.startsWith(PERSON_PREFIX) ? need.slice(PERSON_PREFIX.length) : need;
          return (
            <li key={need} data-testid="recovery-need">
              {name}: use Recovery email on their row under{' '}
              <Link to="/organization" className="font-medium underline underline-offset-2">
                Members
              </Link>
              , or they use Change email under Settings.
            </li>
          );
        })}
      </ul>
    </div>
  );
}
