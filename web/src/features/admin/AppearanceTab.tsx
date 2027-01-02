import { useEffect, useRef, useState, type ChangeEvent, type CSSProperties } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Check, Hash, ImagePlus, MessageSquare, RotateCcw, Trash } from 'lucide-react';
import { SaveBar } from '@teamup/ui/save-bar';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { Button, buttonVariants } from '@teamup/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@teamup/ui/card';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { BRAND_PRESETS, DEFAULT_BRAND_HEX, isHexColor, textOn, tokensFor } from '@/shared/branding';
import { cn } from '@/shared/utils/cn';
import { BRANDING_QUERY_KEY, useBranding } from '@/features/branding/useBranding';
import { CallBackgroundsCard } from './CallBackgroundsCard';
import { OrganizationCard, useOrganizationName } from './OrganizationCard';
import { CallPicturesCard } from './CallPicturesCard';
import { useFileDrop } from '@/features/files/useFileDrop';
import { DropNotice, DropOverlay } from '@/features/files/DropOverlay';

/** The largest logo the server takes. */
const MAX_LOGO_BYTES = 512 * 1024;
const LOGO_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];

/**
 * The organization's colour and logo, for everybody, including the sign-in page.
 *
 * Nothing changes for anybody until it is saved; the preview beside the choices
 * shows what it will look like first. Leaving both alone is TeamUp's own look.
 */
export function AppearanceTab() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const branding = useBranding();
  // The name is saved from the same bar as the colour and logo: one way to save in this section.
  const org = useOrganizationName();
  const fileInput = useRef<HTMLInputElement>(null);

  const [color, setColor] = useState('');
  const [hexText, setHexText] = useState('');
  /** undefined: as saved. null: removed. A string: a new picture, as a data URL. */
  const [logo, setLogo] = useState<string | null | undefined>(undefined);
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState('');

  useEffect(() => {
    if (!branding) return;
    setColor(branding.color);
    setHexText(branding.color);
    setLogo(undefined);
  }, [branding]);

  /** A logo chosen or dropped: checked, then shown in the preview until it is saved. */
  const takeLogo = (file: File) => {
    if (!LOGO_TYPES.includes(file.type)) {
      setProblem('The logo must be a PNG, JPEG, WebP or GIF picture.');
      return;
    }
    if (file.size > MAX_LOGO_BYTES) {
      setProblem('The logo must be 512 KB or smaller.');
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      setLogo(String(reader.result));
      setProblem('');
    };
    reader.onerror = () => setProblem('That picture could not be read.');
    reader.readAsDataURL(file);
  };
  const logoDrop = useFileDrop({
    enabled: !!branding,
    accept: LOGO_TYPES.join(','),
    maxBytes: MAX_LOGO_BYTES,
    multiple: false,
    what: 'a PNG, JPEG, WebP or GIF picture',
    onFiles: ([file]) => {
      setProblem('');
      takeLogo(file);
    },
  });

  if (!branding) {
    return <SkeletonRows rows={3} avatar={false} label="Loading the appearance" className="px-0" />;
  }

  const shownLogo = logo === undefined ? branding.logoUrl : logo ?? '';
  const dirty = color !== branding.color || logo !== undefined;
  const isDefault = color === '' && !shownLogo;

  const pick = (next: string) => {
    setColor(next);
    setHexText(next);
    setProblem('');
  };

  const typeHex = (e: ChangeEvent<HTMLInputElement>) => {
    let value = e.target.value.trim();
    if (value && !value.startsWith('#')) value = `#${value}`;
    setHexText(value);
    if (value === '') setColor('');
    else if (isHexColor(value)) setColor(value.toLowerCase());
  };

  const chooseLogo = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    logoDrop.clearMessage();
    if (file) takeLogo(file);
  };

  const save = async () => {
    setSaving(true);
    setProblem('');
    try {
      if (org.dirty) {
        try {
          await org.save();
        } catch {
          // The card says what went wrong with the name; the colour and logo wait with it.
          return;
        }
      }
      if (dirty) {
        try {
          const res = await orgApi.saveBranding({ color, ...(logo === undefined ? {} : { logo: logo ?? '' }) });
          queryClient.setQueryData(BRANDING_QUERY_KEY, res.data);
        } catch (err) {
          setProblem(apiErrorMessage(err, 'Could not save the appearance.'));
          return;
        }
      }
      toast.success(
        dirty ? 'Appearance saved. Everybody sees it the next time they look.' : 'Organization renamed.'
      );
    } finally {
      setSaving(false);
    }
  };

  const tokens = tokensFor(color);
  const previewStyle = (tokens
    ? { '--primary': tokens.primary, '--ring': tokens.primary, '--primary-foreground': tokens.primaryForeground }
    : {}) as CSSProperties;

  return (
    <div className="space-y-6">
      <OrganizationCard org={org} />
      <Card>
        <CardHeader>
          <CardTitle>Colour and logo</CardTitle>
          <p className="text-sm text-muted-foreground">
            Your organization's colour and logo, for everybody, on every page including sign-in.
          </p>
        </CardHeader>
        <CardContent>
          <div className="grid gap-8 lg:grid-cols-[minmax(0,1fr)_18rem]">
            <div className="min-w-0 space-y-6">
              <fieldset className="space-y-3">
                <legend className="text-sm font-medium">Colour</legend>
                <div className="flex flex-wrap gap-2" role="radiogroup" aria-label="Colour">
                  {BRAND_PRESETS.map((preset) => {
                    const selected = color === preset.color;
                    return (
                      <button
                        key={preset.name}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        aria-label={preset.name}
                        title={preset.name}
                        onClick={() => pick(preset.color)}
                        className={cn(
                          'flex h-9 w-9 items-center justify-center rounded-full ring-offset-2 ring-offset-background transition-shadow focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                          selected && 'ring-2 ring-foreground'
                        )}
                        style={{ backgroundColor: preset.color || DEFAULT_BRAND_HEX }}
                      >
                        {selected && (
                          <Check
                            className={cn(
                              'h-4 w-4',
                              textOn(preset.color || DEFAULT_BRAND_HEX) === 'light' ? 'text-white' : 'text-slate-900'
                            )}
                            aria-hidden="true"
                          />
                        )}
                      </button>
                    );
                  })}
                </div>
                <div className="flex max-w-xs items-end gap-2">
                  <div className="min-w-0 flex-1 space-y-2">
                    <Label htmlFor="brandHex">Or any colour</Label>
                    <Input
                      id="brandHex"
                      value={hexText}
                      onChange={typeHex}
                      placeholder={DEFAULT_BRAND_HEX}
                      autoComplete="off"
                      spellCheck={false}
                      aria-invalid={hexText !== '' && !isHexColor(hexText)}
                    />
                  </div>
                  <input
                    type="color"
                    aria-label="Choose a colour"
                    value={color || DEFAULT_BRAND_HEX}
                    onChange={(e) => pick(e.target.value)}
                    className="h-10 w-12 shrink-0 cursor-pointer rounded-md border border-input bg-background p-1"
                  />
                </div>
                {hexText !== '' && !isHexColor(hexText) && (
                  <p className="text-xs text-destructive">A colour looks like #0b7665.</p>
                )}
              </fieldset>

              <fieldset className="relative space-y-3" data-testid="logo-zone" {...logoDrop.zoneProps}>
                <legend className="text-sm font-medium">Logo</legend>
                <DropOverlay show={logoDrop.dragging} label="Drop the logo here" compact className="-inset-2" testId="logo-drop" />
                <p className="text-xs text-muted-foreground">
                  A PNG, JPEG, WebP or GIF up to 512 KB. Choose one or drop it here. It is shown about 32 pixels high,
                  so a wide logo on a transparent background works best.
                </p>
                <div className="flex flex-wrap items-center gap-3">
                  {shownLogo ? (
                    <img
                      src={shownLogo}
                      alt="Logo"
                      className="h-12 max-w-[12rem] rounded border border-border bg-muted/40 object-contain p-1"
                    />
                  ) : (
                    <span className="flex h-12 w-12 items-center justify-center rounded border border-dashed border-border text-muted-foreground">
                      <Hash className="h-6 w-6" aria-hidden="true" />
                    </span>
                  )}
                  <input
                    ref={fileInput}
                    type="file"
                    accept={LOGO_TYPES.join(',')}
                    className="hidden"
                    onChange={chooseLogo}
                    aria-label="Logo file"
                  />
                  <Button type="button" variant="outline" size="sm" onClick={() => fileInput.current?.click()}>
                    <ImagePlus className="mr-2 h-4 w-4" />
                    {shownLogo ? 'Change logo' : 'Upload logo'}
                  </Button>
                  {shownLogo && (
                    <Button type="button" variant="ghost" size="sm" onClick={() => setLogo(null)}>
                      <Trash className="mr-2 h-4 w-4" />
                      Remove
                    </Button>
                  )}
                </div>
                <DropNotice message={logoDrop.message} testId="logo-drop-message" />
              </fieldset>

              {problem && (
                <p className="text-sm text-destructive" role="alert">
                  {problem}
                </p>
              )}

              <div className="flex flex-wrap gap-2">
                <Button
                  variant="outline"
                  disabled={isDefault}
                  onClick={() => {
                    pick('');
                    setLogo(branding.logoUrl ? null : undefined);
                  }}
                >
                  <RotateCcw aria-hidden="true" />
                  Back to TeamUp's look
                </Button>
              </div>
            </div>

            {/* The choices on a small piece of the app, before anybody else sees them. */}
            <div style={previewStyle} aria-label="Preview" role="group" className="min-w-0">
              <p className="mb-2 text-sm font-medium">Preview</p>
              <div className="overflow-hidden rounded-lg border border-border bg-card">
                <div className="flex h-12 items-center gap-2 border-b border-border px-3">
                  {shownLogo ? (
                    <img src={shownLogo} alt="" className="h-7 max-w-[7rem] object-contain" />
                  ) : (
                    <Hash className="h-7 w-7 text-primary" aria-hidden="true" />
                  )}
                  <span className="truncate font-bold">{shownLogo ? branding.name : 'TeamUp'}</span>
                </div>
                <div className="space-y-3 p-3">
                  <div className="flex items-center gap-3 rounded-lg bg-primary px-3 py-2 text-sm font-medium text-primary-foreground">
                    <MessageSquare className="h-4 w-4" aria-hidden="true" />
                    <span className="flex-1">Chat</span>
                    <span className="rounded-full bg-primary-foreground/20 px-1.5 text-xs">3</span>
                  </div>
                  <div className="flex items-center gap-3 px-3 py-1 text-sm text-muted-foreground">
                    <Hash className="h-4 w-4" aria-hidden="true" />
                    <span className="flex-1">general</span>
                    <span className="rounded-full bg-primary px-1.5 text-xs font-semibold text-primary-foreground">2</span>
                  </div>
                  {/* A picture of a button, not one: nothing here is meant to be pressed. */}
                  <span
                    aria-hidden="true"
                    data-testid="preview-send"
                    className={cn(buttonVariants({ size: 'sm' }), 'pointer-events-none w-full')}
                  >
                    Send
                  </span>
                </div>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>
      {/* Here, at the foot of the whole section, it stays in sight while anything above it changes. */}
      <SaveBar
        dirty={org.dirty || dirty}
        changed={[
          ...(org.dirty ? ['Name'] : []),
          ...(color !== branding.color ? ['Colour'] : []),
          ...(logo !== undefined ? ['Logo'] : []),
        ]}
        blockedReason={org.blockedReason ?? (hexText !== '' && !isHexColor(hexText) ? 'A colour looks like #0b7665.' : undefined)}
        saving={saving}
        onSave={save}
        onDiscard={() => {
          org.discard();
          pick(branding.color);
          setLogo(undefined);
        }}
      />
      <CallPicturesCard />
      <CallBackgroundsCard />
    </div>
  );
}
