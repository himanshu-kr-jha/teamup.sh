import { SegmentedControl } from '@teamup/ui/segmented-control';
import { setDensity, useDensity, type Density } from '@/shared/density';

const OPTIONS: ReadonlyArray<{ value: Density; label: string }> = [
  { value: 'comfortable', label: 'Comfortable' },
  { value: 'compact', label: 'Compact' },
];

/** Comfortable or Compact for the whole app, for this person in this browser. It acts at once. */
export function DensityChoice({ userId, id }: { userId: string | undefined; id?: string }) {
  const density = useDensity(userId);
  return (
    <div id={id}>
      <SegmentedControl
        label="Density"
        value={density}
        options={OPTIONS}
        onChange={(next) => {
          if (userId) setDensity(userId, next);
        }}
      />
    </div>
  );
}
