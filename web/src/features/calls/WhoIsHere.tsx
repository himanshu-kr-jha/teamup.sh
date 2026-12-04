import { Users } from 'lucide-react';
import { UserAvatar, usePictures } from '@/shared/components/UserAvatar';
import { cn } from '@/shared/utils/cn';
import { facesAndRest, type CallPerson } from './prejoin';

/**
 * Faces of whoever is in a call already, and a sentence saying who: on the screen
 * before a call ("Asha and Ravi are here") and on a ring ("are in the call").
 * Read out when it changes, since it is looked at again while it is open.
 */
export function WhoIsHere({
  people,
  sentence,
  note,
  label = 'Who is here',
  className,
}: {
  people: CallPerson[];
  sentence: string;
  /** A second line under the sentence. */
  note?: string;
  label?: string;
  className?: string;
}) {
  const pictures = usePictures();
  const { faces, rest } = facesAndRest(people);
  return (
    <div className={cn('flex min-h-10 items-center gap-3', className)} role="status" aria-live="polite" aria-label={label}>
      {faces.length === 0 ? (
        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground" aria-hidden="true">
          <Users className="h-4 w-4" />
        </span>
      ) : (
        <div className="flex shrink-0 -space-x-2" aria-hidden="true">
          {faces.map((p) => (
            <UserAvatar key={p.userId} name={p.userName} src={pictures(p.userId)} className="h-9 w-9 ring-2 ring-background" decorative />
          ))}
          {rest > 0 && (
            <span className="flex h-9 min-w-9 items-center justify-center rounded-full bg-muted px-1.5 text-xs font-medium text-muted-foreground ring-2 ring-background">
              +{rest}
            </span>
          )}
        </div>
      )}
      <p className="min-w-0 break-anywhere text-sm">
        <span className="font-medium">{sentence}</span>
        {note && <span className="block text-muted-foreground">{note}</span>}
      </p>
    </div>
  );
}
