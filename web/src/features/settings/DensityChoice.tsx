import { SegmentedControl } from '@teamup/ui/segmented-control';
import { useEffect } from 'react';
import { adoptPendingDensity, chooseDensity, useDensity, type Density } from '@/shared/density';

const OPTIONS: ReadonlyArray<{ value: Density; label: string }> = [
  { value: 'comfortable', label: 'Comfortable' },
  { value: 'compact', label: 'Compact' },
];

/** Comfortable or Compact for the whole app, for this person in this browser. It acts at once. */
export function DensityChoice({ userId, id }: { userId: string | undefined; id?: string }) {
  const density = useDensity(userId);
  // A click made while the person was still loading is theirs once they are known.
  useEffect(() => adoptPendingDensity(userId), [userId]);
  return (
    <div id={id}>
      <SegmentedControl
        label="Density"
        value={density}
        options={OPTIONS}
        onChange={(next) => chooseDensity(userId, next)}
      />
    </div>
  );
}
