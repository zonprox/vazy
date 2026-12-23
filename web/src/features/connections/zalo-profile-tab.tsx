import * as React from "react";
import {
  RotateCcwIcon,
  TrashIcon,
  UploadIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useI18n } from "@/i18n/context";
import { formatDateTime } from "@/i18n/formatters";
import {
  zaloApi,
  type ZaloAvatarHistoryDTO,
  type ZaloProfileDTO,
} from "@/lib/api-zalo";

const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
const ALLOWED_IMAGE_MIME = new Set(["image/jpeg", "image/png", "image/webp"]);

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
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [profile, setProfile] = React.useState<ZaloProfileDTO | null>(null);
  const [avatars, setAvatars] = React.useState<ZaloAvatarHistoryDTO[]>([]);

  const [displayName, setDisplayName] = React.useState("");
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
    setLoading(true);
    setLoadError(null);
    try {
      const [profileRes, avatarList] = await Promise.all([
        zaloApi.account.getProfile(accountId),
        zaloApi.account.listAvatars(accountId),
      ]);
      const p = profileRes.profile;
      setProfile(p);
      setAvatars(avatarList);
      setDisplayName(p.display_name || p.zalo_name || "");
      setGender(p.gender ?? 0);
      setDob(normalizeDobForInput(p.dob ?? ""));
      setBio(p.bio ?? "");
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void load();
  }, [load]);

  const handleProfileSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const trimmedName = displayName.trim();
    if (!trimmedName) return;
    setSavingProfile(true);
    try {
      const res = await zaloApi.account.updateProfile(accountId, {
        name: trimmedName,
        gender,
        ...(dob ? { dob } : {}),
      });
      setProfile(res.profile);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      await onAccountUpdated();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingProfile(false);
    }
  };

  const handleBioSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setSavingBio(true);
    try {
      await zaloApi.account.updateBio(accountId, bio.trim());
      setProfile((prev) => (prev ? { ...prev, bio: bio.trim() } : prev));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingBio(false);
    }
  };

  const handleAvatarSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (!ALLOWED_IMAGE_MIME.has(file.type) || file.size > MAX_IMAGE_BYTES) {
      toast.add({ title: t.common.errorGeneric, type: "error" });
      return;
    }

    setUploadingAvatar(true);
    try {
      const fd = new FormData();
      fd.set("file", file);
      const res = await zaloApi.account.uploadAvatar(accountId, fd);
      setProfile((prev) => (prev ? { ...prev, avatar_url: res.avatar_url } : prev));
      const updatedAvatars = await zaloApi.account.listAvatars(accountId);
      setAvatars(updatedAvatars);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      await onAccountUpdated();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUploadingAvatar(false);
    }
  };

  const handleReuseAvatar = async (photoId: string) => {
    setReusingPhotoId(photoId);
    try {
      const res = await zaloApi.account.reuseAvatar(accountId, photoId);
      setProfile((prev) => (prev ? { ...prev, avatar_url: res.avatar_url } : prev));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      await onAccountUpdated();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setReusingPhotoId(null);
    }
  };

  const confirmDeleteAvatar = async () => {
    if (!deleteTarget) return;
    setDeletingAvatar(true);
    try {
      await zaloApi.account.deleteAvatar(accountId, deleteTarget.photo_id);
      setAvatars((prev) => prev.filter((item) => item.photo_id !== deleteTarget.photo_id));
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDeletingAvatar(false);
      setDeleteTarget(null);
    }
  };

  if (loading) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-24 w-full rounded-3xl" />
        <Skeleton className="h-56 w-full rounded-3xl" />
        <Skeleton className="h-32 w-full rounded-3xl" />
      </div>
    );
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  const fallbackText = (displayName || profile?.zalo_name || "ZL").slice(0, 2).toUpperCase();

  return (
    <div className="flex flex-col gap-6">
      <Card variant="surface" size="sm">
        <CardHeader>
          <div className="flex flex-wrap items-center gap-4">
            <Avatar className="size-16 shrink-0">
              {profile?.avatar_url ? (
                <AvatarImage
                  src={profile.avatar_url}
                  alt={profile.display_name || profile.zalo_name}
                />
              ) : null}
              <AvatarFallback>{fallbackText}</AvatarFallback>
            </Avatar>
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <CardTitle className="truncate">
                {profile?.display_name || profile?.zalo_name || "—"}
              </CardTitle>
              <CardDescription className="truncate font-mono text-xs">
                {[profile?.phone_number, profile?.username, profile?.user_id]
                  .filter(Boolean)
                  .join(" · ") || "—"}
              </CardDescription>
            </div>
            <div>
              <input
                ref={fileInputRef}
                type="file"
                accept="image/jpeg,image/png,image/webp"
                className="sr-only"
                aria-label={t.connections.zaloSettings.uploadAvatarAction}
                onChange={(e) => void handleAvatarSelected(e)}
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
            </div>
          </div>
        </CardHeader>
      </Card>

      <form onSubmit={(e) => void handleProfileSubmit(e)} className="flex flex-col gap-4">
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="zalo-profile-name">
              {t.connections.zaloSettings.displayNameLabel}
            </FieldLabel>
            <Input
              id="zalo-profile-name"
              name="display_name"
              required
              value={displayName}
              onCompositionEnd={onCompositionEnd}
              onKeyDown={blockImeEnter}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </Field>

          <Field>
            <FieldTitle id="zalo-profile-gender-label">
              {t.connections.zaloSettings.genderLabel}
            </FieldTitle>
            <ToggleGroup
              size="sm"
              variant="outline"
              spacing={0}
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

          <Field>
            <FieldLabel htmlFor="zalo-profile-dob">
              {t.connections.zaloSettings.dobLabel}
            </FieldLabel>
            <Input
              id="zalo-profile-dob"
              name="dob"
              type="date"
              value={dob}
              onChange={(e) => setDob(e.target.value)}
            />
          </Field>
        </FieldGroup>

        <div className="flex justify-end">
          <Button type="submit" variant="brand" size="sm" disabled={savingProfile}>
            {savingProfile ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.common.save}</span>
          </Button>
        </div>
      </form>

      <Separator />

      <form onSubmit={(e) => void handleBioSubmit(e)} className="flex flex-col gap-4">
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="zalo-profile-bio">
              {t.connections.zaloSettings.bioLabel}
            </FieldLabel>
            <Textarea
              id="zalo-profile-bio"
              name="bio"
              rows={3}
              value={bio}
              onCompositionEnd={onCompositionEnd}
              onKeyDown={blockImeEnter}
              onChange={(e) => setBio(e.target.value)}
            />
          </Field>
        </FieldGroup>
        <div className="flex justify-end">
          <Button type="submit" variant="outline" size="sm" disabled={savingBio}>
            {savingBio ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.common.save}</span>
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
              {avatars.map((item) => {
                const isReusing = reusingPhotoId === item.photo_id;
                return (
                  <Card key={item.photo_id} variant="surface" size="sm">
                    <CardHeader className="items-center text-center">
                      <Avatar className="size-16">
                        <AvatarImage
                          src={item.thumb_url || item.url}
                          alt={t.connections.zaloSettings.avatarHistoryTitle}
                        />
                        <AvatarFallback>{fallbackText}</AvatarFallback>
                      </Avatar>
                      <CardDescription className="text-xs tabular-nums">
                        {formatDateTime(item.created_at, locale)}
                      </CardDescription>
                    </CardHeader>
                    <CardFooter className="justify-center gap-1.5">
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        disabled={isReusing}
                        onClick={() => void handleReuseAvatar(item.photo_id)}
                      >
                        {isReusing ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <RotateCcwIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.connections.zaloSettings.reuseAvatarAction}</span>
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={t.connections.zaloSettings.deleteAvatarAction}
                        onClick={() => setDeleteTarget(item)}
                      >
                        <TrashIcon aria-hidden="true" />
                      </Button>
                    </CardFooter>
                  </Card>
                );
              })}
            </div>
          </section>
        </>
      ) : null}

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t.common.confirmDeleteTitle}</AlertDialogTitle>
            <AlertDialogDescription>{t.common.confirmDeleteDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletingAvatar}>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingAvatar}
              onClick={() => void confirmDeleteAvatar()}
            >
              {deletingAvatar ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.delete}</span>
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
