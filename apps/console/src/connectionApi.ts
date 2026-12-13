import type {
  ConnectionAuthorization,
  ConnectionAuthorizationInput,
  ConnectionDetail,
  ConnectionHealth,
  ConnectionPreset,
  LinkedAccount,
} from "../../../packages/client/src/generated/types.ts";
import { call } from "./api.ts";
export type { ConnectionPreset, ConnectionHealth, ConnectionDetail, LinkedAccount };
const path = (provider: string) => `/api/v1/connections/${encodeURIComponent(provider)}`;
export const connectionApi = {
  detail: (provider: string) => call<ConnectionDetail>("GET", path(provider)),
  presets: () => call<ConnectionPreset[]>("GET", "/api/v1/connections/presets"),
  authorize: (provider: string, input?: ConnectionAuthorizationInput) =>
    call<ConnectionAuthorization>("POST", `${path(provider)}/authorize`, input),
  /** The callback is a stable route, outside /api/v1: the provider's registration names it (RFC 0022). */
  complete: (provider: string, state: string, code: string, installation_id?: string) =>
    call<void>("POST", `/api/connections/${encodeURIComponent(provider)}/callback`, {
      state,
      code,
      ...(installation_id ? { installation_id } : {}),
    }),
  /** Ends the account link consent a state names; no code goes with it. */
  endConsent: (state: string) => call<void>("POST", "/api/v1/connections/consents/end", { state }),
  disconnect: (provider: string) => call<void>("DELETE", path(provider)),
  check: (provider: string) => call<ConnectionHealth>("POST", `${path(provider)}/check`),
  checkClient: (id: string) =>
    call<ConnectionHealth>("POST", `/api/v1/clients/${encodeURIComponent(id)}/check`),
  /** Who linked a GitHub or Slack account on a client's surface. */
  linkedAccounts: (client: string) =>
    call<{ accounts: LinkedAccount[] }>(
      "GET",
      `/api/v1/clients/${encodeURIComponent(client)}/accounts`,
    ).then((r) => r.accounts),
  /** An administrator unlinks the account a surface user linked. */
  unlinkAccount: (client: string, account: string) =>
    call<void>(
      "DELETE",
      `/api/v1/clients/${encodeURIComponent(client)}/accounts/${encodeURIComponent(account)}`,
    ),
  useSource: (name: string, oauth: "drive" | "onedrive") =>
    call("PUT", `/api/v1/knowledge/${encodeURIComponent(name)}/credential`, { oauth }),
};
