import { useState } from 'react';
import { Input } from '@/shared/components/ui/input';
import { FormField } from '@/shared/components/FormField';
import { caretAfterTyping, channelNameProblem, finishChannelName, typeChannelName } from './channelName';

/**
 * The name box of a channel, in the new-channel and the rename dialogs. It
 * converts as the person types (see channelName.ts), keeping the caret where
 * they were, and once it has changed something they typed it says under the
 * box what the name will be.
 */
export function ChannelNameField({
  value,
  onChange,
  outcome,
  autoFocus,
}: {
  /** What the box holds, already converted. */
  value: string;
  onChange: (value: string) => void;
  /** The start of the line under the box: "Will be created as". */
  outcome: string;
  autoFocus?: boolean;
}) {
  // Set once something typed was changed, so the line does not come and go
  // with each letter; an emptied box starts again.
  const [converted, setConverted] = useState(false);

  const final = finishChannelName(value);
  const problem = channelNameProblem(value);
  const preview = final && !problem && (converted || final !== value) ? `${outcome} #${final}` : undefined;

  return (
    <FormField name="name" label="Name" error={problem} hint={preview}>
      <Input
        id="channelName"
        value={value}
        onChange={(e) => {
          const raw = e.target.value;
          const next = typeChannelName(raw);
          if (next !== raw) {
            // Converted in the box itself, caret and all, before React renders:
            // a space typed beside a hyphen leaves the name as it was, and React
            // would otherwise put the caret at the end.
            const caret = caretAfterTyping(raw, e.target.selectionStart ?? raw.length);
            e.target.value = next;
            e.target.setSelectionRange(caret, caret);
            setConverted(true);
          }
          if (!next) setConverted(false);
          onChange(next);
        }}
        placeholder="team-design"
        autoComplete="off"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        autoFocus={autoFocus}
      />
    </FormField>
  );
}
