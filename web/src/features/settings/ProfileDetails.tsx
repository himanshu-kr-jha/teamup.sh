import { useState } from 'react';
import { Input } from '@teamup/ui/input';
import { SaveBar } from '@teamup/ui/save-bar';
import { FormField } from '@/shared/components/FormField';
import { limitProblem } from '@/shared/utils/nameLimit';

export interface ProfileValues {
  name: string;
  jobTitle: string;
}

/**
 * Your display name and company role, saved together with the Save bar. What
 * you have not touched follows what is saved, so values that arrive late (a
 * hard refresh) show without a false "not saved".
 */
export function ProfileDetails({
  saved,
  onSave,
}: {
  saved: ProfileValues;
  /** Throws to keep the changes on screen. */
  onSave: (values: ProfileValues) => Promise<void> | void;
}) {
  const [draft, setDraft] = useState<Partial<ProfileValues>>({});
  const name = draft.name ?? saved.name;
  const jobTitle = draft.jobTitle ?? saved.jobTitle;
  const nameChanged = name.trim() !== saved.name;
  const titleChanged = jobTitle !== saved.jobTitle;
  const changed = [...(nameChanged ? ['Display name'] : []), ...(titleChanged ? ['Company role'] : [])];
  const nameTooLong = limitProblem(name, 100);
  const blockedReason = !name.trim() ? 'Your display name cannot be empty.' : (nameTooLong ?? undefined);

  return (
    <div className="space-y-4">
      <FormField name="name" label="Display name" error={nameTooLong ?? undefined}>
        <Input id="profileName" value={name} onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))} />
      </FormField>
      <FormField name="jobTitle" label="Company role" hint="What you do here. Everyone in your organization sees it beside your name.">
        <Input
          id="profileJobTitle"
          value={jobTitle}
          maxLength={80}
          placeholder="For example, AI/ML Engineer"
          onChange={(e) => setDraft((d) => ({ ...d, jobTitle: e.target.value }))}
        />
      </FormField>
      <SaveBar
        dirty={changed.length > 0}
        changed={changed}
        blockedReason={blockedReason}
        onDiscard={() => setDraft({})}
        onSave={async () => {
          await onSave({ name: name.trim(), jobTitle });
          setDraft({});
        }}
      />
    </div>
  );
}
