import { defaultCopy } from "@humagen/components";
import { UsersIcon } from "@humagen/renderweb";
import { Input } from "@humagen/renderweb/ui/input";
import { NativeSelect } from "@humagen/renderweb/ui/native-select";
import { Switch } from "@humagen/renderweb/ui/switch";
import { useEffect, useState } from "react";
import { ApiError, api, call, type RouterSettings as Router } from "./api.ts";
import { SettingRow } from "./SettingsParts.tsx";
import { boxedRows } from "./ui.tsx";

const copy = defaultCopy.routerSettings;
const off: Router = { enabled: false, provider: "", model: "" };

/**
 * The workspace's router: whether a model asks agents to join a message that
 * names none, and which provider and model it runs on. The providers offered
 * are those set up for the workspace; the router never holds a key.
 */
export function RouterSettings({
  router,
  canEdit,
  onSaved,
  onProblem,
}: {
  router: Router | undefined;
  /** May manage model providers (clients:write), which changing the router takes. */
  canEdit: boolean;
  onSaved: (saved: Router) => void;
  onProblem: (message: string | null) => void;
}) {
  const now = router ?? off;
  // Saved on its own route, so a workspace settings save never carries it.
  const onSave = (next: Router) => {
    onProblem(null);
    call<Router>("PUT", "/api/v1/settings/router", next)
      .then(onSaved)
      .catch((e: unknown) => onProblem(e instanceof ApiError ? e.message : copy.failed));
  };
  const [providers, setProviders] = useState<string[]>([]);
  useEffect(() => {
    let live = true;
    api
      .modelProviders()
      .then((list) => {
        if (live) setProviders(list.filter((p) => p.declared).map((p) => p.name));
      })
      // With none read, the saved provider is still shown.
      .catch(() => {});
    return () => {
      live = false;
    };
  }, []);
  const choices =
    now.provider && !providers.includes(now.provider) ? [now.provider, ...providers] : providers;
  const ready = now.provider !== "" && now.model.trim() !== "";

  return (
    <section aria-label={copy.title} className={boxedRows}>
      <SettingRow
        id="workspace-router"
        label={copy.enabled}
        icon={<UsersIcon size={18} />}
        hint={canEdit ? copy.enabledHint : `${copy.enabledHint} ${copy.denied}`}
        control={
          <Switch
            id="workspace-router"
            aria-describedby="workspace-router-hint"
            checked={now.enabled}
            disabled={!canEdit || (!now.enabled && !ready)}
            onCheckedChange={(enabled) => onSave({ ...now, enabled })}
          />
        }
      />
      <SettingRow
        id="workspace-router-provider"
        label={copy.provider}
        hint={copy.providerHint}
        field
        control={
          <NativeSelect
            id="workspace-router-provider"
            aria-describedby="workspace-router-provider-hint"
            value={now.provider}
            disabled={!canEdit}
            // With no provider the router cannot run, so it is turned off.
            onChange={(e) =>
              onSave({
                ...now,
                provider: e.target.value,
                enabled: now.enabled && e.target.value !== "",
              })
            }
          >
            <option value="">{copy.noProvider}</option>
            {choices.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </NativeSelect>
        }
      />
      <SettingRow
        id="workspace-router-model"
        label={copy.model}
        hint={copy.modelHint}
        field
        control={
          <Input
            id="workspace-router-model"
            aria-describedby="workspace-router-model-hint"
            placeholder={copy.modelPlaceholder}
            maxLength={200}
            disabled={!canEdit}
            defaultValue={now.model}
            key={now.model}
            onBlur={(e) => {
              const model = e.target.value.trim();
              if (model !== now.model)
                onSave({ ...now, model, enabled: now.enabled && model !== "" });
            }}
          />
        }
      />
    </section>
  );
}
