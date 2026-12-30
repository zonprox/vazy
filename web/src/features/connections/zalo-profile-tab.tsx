import * as React from "react";
import {
  RotateCcwIcon,
  TrashIcon,
  UploadIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { CopyButton } from "@/components/copy-button";
import { DatePicker } from "@/components/date-picker";
import { FileInput } from "@/components/file-input";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDateTime } from "@/i18n/formatters";
import {
  zaloApi,
  type ZaloAvatarHistoryDTO,
  type ZaloProfileDTO,
} from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";

const MAX_IMAGE_BYTES = 5 * 1024 * 1024;
const ALLOWED_IMAGE_MIME = new Set(["image/jpeg", "image/png", "image/webp"]);
const DOB_START_MONTH = new Date(1920, 0);
const DOB_END_MONTH = new Date(new Date().getFullYear(), 11);

function normalizeDobForInput(raw: string): string {
  const trimmed = raw.trim();
  if (/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) return trimmed;
  const dmy = /^(\d{2})\/(\d{2})\/(\d{4})$/.exec(trimmed);
  if (dmy) {
    return `${dmy[3]}-${dmy[2]}-${dmy[1]}`;
  }
  return "";
}

export function ZaloProfileTab({
  accountId,
  onAccountUpdated,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  onAccountUpdated: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { locale, t } = useI18n();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);
  const nameInputRef = React.useRef<HTMLInputElement | null>(null);
  const reqIdRef = React.useRef(0);
  const accountIdRef = React.useRef(accountId);
  React.useLayoutEffect(() => {
    accountIdRef.current = accountId;
  });

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [profile, setProfile] = React.useState<ZaloProfileDTO | null>(null);
  const [avatars, setAvatars] = React.useState<ZaloAvatarHistoryDTO[]>([]);

  const [displayName, setDisplayName] = React.useState("");
  const [nameTouched, setNameTouched] = React.useState(false);
  const [nameError, setNameError] = React.useState<string | null>(null);
  const [gender, setGender] = React.useState<number>(0);
  const [dob, setDob] = React.useState("");
  const [bio, setBio] = React.useState("");

  const [savingProfile, setSavingProfile] = React.useState(false);
  const [savingBio, setSavingBio] = React.useState(false);
  const [uploadingAvatar, setUploadingAvatar] = React.useState(false);
  const [reusingPhotoId, setReusingPhotoId] = React.useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<ZaloAvatarHistoryDTO | null>(null);
  const [deletingAvatar, setDeletingAvatar] = React.useState(false);

  const load = React.useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setLoadError(null);
    setNameTouched(false);
    setNameError(null);
    try {
      const [profileResult, avatarsResult] = await Promise.allSettled([
        zaloApi.account.getProfile(accountId),
        zaloApi.account.listAvatars(accountId),
      ]);
      if (reqIdRef.current !== reqId) return;
      if (profileResult.status === "rejected") {
        throw profileResult.reason;
      }
      const p = profileResult.value.profile;
      setProfile(p);
      setAvatars(avatarsResult.status === "fulfilled" ? avatarsResult.value : []);
      setDisplayName(p.display_name || p.zalo_name || "");
      setGender(p.gender ?? 0);
      setDob(normalizeDobForInput(p.dob ?? ""));
      setBio(p.bio ?? "");
    } catch (err) {
      if (reqIdRef.current !== reqId) return;
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (reqIdRef.current === reqId) {
        setLoading(false);
      }
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    setDeleteTarget(null);
    setReusingPhotoId(null);
    setSavingProfile(false);
    setSavingBio(false);
    setUploadingAvatar(false);
    setDeletingAvatar(false);
    void load();
    return () => {
      reqIdRef.current += 1;
    };
  }, [load]);

  const handleProfileSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const targetAccountId = accountId;
    const trimmedName = displayName.trim();
    if (!trimmedName) {
      setNameError(t.common.fieldRequired);
      nameInputRef.current?.focus();
      return;
    }
    setNameError(null);
    setSavingProfile(true);
    try {
      const res = await zaloApi.account.updateProfile(targetAccountId, {
        name: trimmedName,
        gender,
        ...(dob ? { dob } : {}),
      });
      if (accountIdRef.current !== targetAccountId) return;
      setProfile(res.profile);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      await onAccountUpdated();
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setSavingProfile(false);
      }
    }
  };

  const handleBioSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const targetAccountId = accountId;
    setSavingBio(true);
    try {
      await zaloApi.account.updateBio(targetAccountId, bio.trim());
      if (accountIdRef.current !== targetAccountId) return;
      setProfile((prev) => (prev ? { ...prev, bio: bio.trim() } : prev));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setSavingBio(false);
      }
    }
  };

  const handleAvatarSelected = async (files: FileList) => {
    const file = files[0];
    if (!file) return;
    if (!ALLOWED_IMAGE_MIME.has(file.type) || file.size > MAX_IMAGE_BYTES) {
      toast.add({ title: t.common.invalidImageFile, type: "error" });
      return;
    }

    const targetAccountId = accountId;
    setUploadingAvatar(true);
    try {
      const fd = new FormData();
      fd.set("file", file);
      const res = await zaloApi.account.uploadAvatar(targetAccountId, fd);
      if (accountIdRef.current !== targetAccountId) return;
      setProfile((prev) => (prev ? { ...prev, avatar_url: res.avatar_url } : prev));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      await onAccountUpdated();
      if (accountIdRef.current !== targetAccountId) return;
      try {
        const updatedAvatars = await zaloApi.account.listAvatars(targetAccountId);
        if (accountIdRef.current !== targetAccountId) return;
        setAvatars(updatedAvatars);
      } catch (refreshErr) {
        if (accountIdRef.current !== targetAccountId) return;
        toast.add({
          title: refreshErr instanceof Error ? refreshErr.message : t.common.loadFailedTitle,
          type: "error",
        });
      }
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setUploadingAvatar(false);
      }
    }
  };

  const handleReuseAvatar = async (photoId: string) => {
    const targetAccountId = accountId;
    setReusingPhotoId(photoId);
    try {
      const res = await zaloApi.account.reuseAvatar(targetAccountId, photoId);
      if (accountIdRef.current !== targetAccountId) return;
      setProfile((prev) => (prev ? { ...prev, avatar_url: res.avatar_url } : prev));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      await onAccountUpdated();
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setReusingPhotoId(null);
      }
    }
  };

  const confirmDeleteAvatar = async () => {
    if (!deleteTarget) return;
    const targetAccountId = accountId;
    const targetPhotoId = deleteTarget.photo_id;
    setDeletingAvatar(true);
    try {
      await zaloApi.account.deleteAvatar(targetAccountId, targetPhotoId);
      if (accountIdRef.current !== targetAccountId) return;
      setAvatars((prev) => prev.filter((item) => item.photo_id !== targetPhotoId));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setDeletingAvatar(false);
        setDeleteTarget(null);
      }
    }
  };

  if (loading) {
    return <SectionLoadingSkeleton variant="profile" rows={3} />;
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  const profileName = displayName || profile?.zalo_name || "";
  const fallbackText = initialsFromName(profileName);
  const profileAvatarSrc = sanitizeImageSrc(profile?.avatar_url);

  return (
    <div className="flex flex-col gap-6">
      <Card variant="surface" size="sm">
        <CardHeader>
          <div className="flex min-w-0 items-center gap-4">
            <Avatar size="2xl">
              {profileAvatarSrc ? (
                <AvatarImage
                  src={profileAvatarSrc}
                  alt={profile?.display_name || profile?.zalo_name || t.connections.zaloSettings.profileTab}
                />
              ) : null}
              <AvatarFallback>{fallbackText}</AvatarFallback>
            </Avatar>
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <CardTitle render={<h3 />} className="truncate">
                {profile?.display_name || profile?.zalo_name || "—"}
              </CardTitle>
              <CardDescription className="flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-xs">
                {profile?.phone_number ? (
                  <span className="inline-flex items-center gap-1 tabular-nums">
                    <span>{profile.phone_number}</span>
                    <CopyButton value={profile.phone_number} label={t.common.copy} />
                  </span>
                ) : null}
                {profile?.username ? (
                  <span className="inline-flex items-center gap-1">
                    <span>@{profile.username}</span>
                    <CopyButton value={`@${profile.username}`} label={t.common.copy} />
                  </span>
                ) : null}
                {profile?.user_id ? (
                  <span className="inline-flex items-center gap-1 tabular-nums">
                    <span>{profile.user_id}</span>
                    <CopyButton value={profile.user_id} label={t.common.copy} />
                  </span>
                ) : null}
                {!profile?.phone_number && !profile?.username && !profile?.user_id ? "—" : null}
              </CardDescription>
            </div>
          </div>
          <CardAction>
            <FileInput
              ref={fileInputRef}
              accept="image/jpeg,image/png,image/webp"
              onFilesChange={(files) => void handleAvatarSelected(files)}
            />
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={uploadingAvatar}
              onClick={() => fileInputRef.current?.click()}
            >
              {uploadingAvatar ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <UploadIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.connections.zaloSettings.uploadAvatarAction}</span>
            </Button>
          </CardAction>
        </CardHeader>
      </Card>

      <form onSubmit={(e) => void handleProfileSubmit(e)} noValidate className="flex flex-col gap-4">
        <FieldGroup>
          <Field
            data-invalid={nameError ? true : undefined}
            data-disabled={savingProfile || undefined}
          >
            <FieldLabel htmlFor="zalo-profile-name">
              {t.connections.zaloSettings.displayNameLabel}
            </FieldLabel>
            <Input
              ref={nameInputRef}
              id="zalo-profile-name"
              name="display_name"
              autoComplete="name"
              required
              disabled={savingProfile}
              value={displayName}
              aria-invalid={Boolean(nameError)}
              aria-describedby={nameError ? "zalo-profile-name-error" : undefined}
              onCompositionEnd={onCompositionEnd}
              onKeyDown={blockImeEnter}
              onChange={(e) => {
                setDisplayName(e.target.value);
                setNameTouched(true);
                if (nameError && e.target.value.trim()) setNameError(null);
              }}
              onBlur={() => {
                if (nameTouched && !displayName.trim()) setNameError(t.common.fieldRequired);
              }}
            />
            {nameError ? <FieldError id="zalo-profile-name-error">{nameError}</FieldError> : null}
          </Field>

          <Field data-disabled={savingProfile || undefined}>
            <FieldTitle id="zalo-profile-gender-label">
              {t.connections.zaloSettings.genderLabel}
            </FieldTitle>
            <ToggleGroup
              size="sm"
              variant="outline"
              spacing={0}
              disabled={savingProfile}
              aria-labelledby="zalo-profile-gender-label"
              value={[String(gender)]}
              onValueChange={(vals) => {
                const next = vals[0];
                if (next !== undefined) {
                  setGender(Number(next));
                }
              }}
            >
              <ToggleGroupItem value="0">
                {t.connections.zaloSettings.genderUnspecified}
              </ToggleGroupItem>
              <ToggleGroupItem value="1">
                {t.connections.zaloSettings.genderMale}
              </ToggleGroupItem>
              <ToggleGroupItem value="2">
                {t.connections.zaloSettings.genderFemale}
              </ToggleGroupItem>
            </ToggleGroup>
          </Field>

          <Field data-disabled={savingProfile || undefined}>
            <FieldLabel htmlFor="zalo-profile-dob">
              {t.connections.zaloSettings.dobLabel}
            </FieldLabel>
            <DatePicker
              id="zalo-profile-dob"
              value={dob}
              onValueChange={setDob}
              disabled={savingProfile}
              captionLayout="dropdown"
              startMonth={DOB_START_MONTH}
              endMonth={DOB_END_MONTH}
            />
          </Field>
        </FieldGroup>

        <div className="flex justify-end">
          <Button type="submit" variant="brand" size="sm" disabled={savingProfile}>
            {savingProfile ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.connections.zaloSettings.saveProfileAction}</span>
          </Button>
        </div>
      </form>

      <Separator />

      <form onSubmit={(e) => void handleBioSubmit(e)} noValidate className="flex flex-col gap-4">
        <FieldGroup>
          <Field data-disabled={savingBio || undefined}>
            <FieldLabel htmlFor="zalo-profile-bio">
              {t.connections.zaloSettings.bioLabel}
            </FieldLabel>
            <Textarea
              id="zalo-profile-bio"
              name="bio"
              rows={3}
              disabled={savingBio}
              value={bio}
              onCompositionEnd={onCompositionEnd}
              onKeyDown={blockImeEnter}
              onChange={(e) => setBio(e.target.value)}
            />
          </Field>
        </FieldGroup>
        <div className="flex justify-end">
          <Button type="submit" variant="brand" size="sm" disabled={savingBio}>
            {savingBio ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.connections.zaloSettings.saveBioAction}</span>
          </Button>
        </div>
      </form>

      {avatars.length > 0 ? (
        <>
          <Separator />
          <section className="flex flex-col gap-3" aria-labelledby="avatar-history-heading">
            <h3 id="avatar-history-heading" className="font-heading text-sm font-medium">
              {t.connections.zaloSettings.avatarHistoryTitle}
            </h3>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
              {avatars.map((item, idx) => {
                const isReusing = reusingPhotoId === item.photo_id;
                const avatarBusy = reusingPhotoId !== null || deletingAvatar;
                const formattedDate = formatDateTime(item.created_at, locale);
                const itemLabel = formattedDate || `#${idx + 1}`;
                const itemAvatarSrc = sanitizeImageSrc(item.thumb_url || item.url);
                return (
                  <ContextMenu key={item.photo_id}>
                    <ContextMenuTrigger
                      className="select-text"
                      render={<Card variant="surface" size="sm" />}
                    >
                      <CardHeader className="items-center text-center">
                        <Avatar size="2xl">
                          {itemAvatarSrc ? (
                            <AvatarImage
                              src={itemAvatarSrc}
                              alt={`${t.connections.zaloSettings.avatarHistoryTitle} — ${itemLabel}`}
                            />
                          ) : null}
                          <AvatarFallback>{fallbackText}</AvatarFallback>
                        </Avatar>
                        <CardTitle render={<h4 />} className="sr-only">
                          {itemLabel}
                        </CardTitle>
                        <CardDescription className="text-xs tabular-nums">
                          {formattedDate}
                        </CardDescription>
                      </CardHeader>
                      <Separator className="mt-auto" />
                      <CardFooter className="flex-wrap justify-center gap-1.5">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={avatarBusy}
                          aria-label={`${t.connections.zaloSettings.reuseAvatarAction} — ${itemLabel}`}
                          onClick={() => void handleReuseAvatar(item.photo_id)}
                        >
                          {isReusing ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <RotateCcwIcon data-icon="inline-start" aria-hidden="true" />
                          )}
                          <span>{t.connections.zaloSettings.reuseAvatarAction}</span>
                        </Button>
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                disabled={avatarBusy}
                                aria-label={interpolate(t.common.deleteItemAria, { name: itemLabel })}
                                onClick={() => setDeleteTarget(item)}
                              />
                            }
                          >
                            <TrashIcon aria-hidden="true" />
                          </TooltipTrigger>
                          <TooltipContent>
                            {t.connections.zaloSettings.deleteAvatarAction}
                          </TooltipContent>
                        </Tooltip>
                      </CardFooter>
                    </ContextMenuTrigger>
                    <ContextMenuContent finalFocus={menuFinalFocus}>
                      <ContextMenuGroup>
                        <ContextMenuLabel className="truncate">{itemLabel}</ContextMenuLabel>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuItem
                          disabled={avatarBusy}
                          onClick={() => void handleReuseAvatar(item.photo_id)}
                        >
                          <RotateCcwIcon aria-hidden="true" />
                          <span>{t.connections.zaloSettings.reuseAvatarAction}</span>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuItem
                          variant="destructive"
                          disabled={avatarBusy}
                          onClick={() => runDialogAction(() => setDeleteTarget(item))}
                        >
                          <TrashIcon aria-hidden="true" />
                          <span>{t.connections.zaloSettings.deleteAvatarAction}</span>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                    </ContextMenuContent>
                  </ContextMenu>
                );
              })}
            </div>
          </section>
        </>
      ) : null}

      <ConfirmAlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={
          deleteTarget
            ? interpolate(t.connections.zaloSettings.deleteItemConfirmTitle, {
                name:
                  formatDateTime(deleteTarget.created_at, locale) ||
                  t.connections.zaloSettings.avatarHistoryTitle,
              })
            : t.common.confirmDeleteTitle
        }
        description={t.common.confirmDeleteDescription}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={deletingAvatar}
        onConfirm={confirmDeleteAvatar}
      />
    </div>
  );
}
