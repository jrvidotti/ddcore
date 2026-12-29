// Why `ddcore dev` refused its last hot reload. The site goes on with the last
// apps that loaded, so without this nothing on the screen says the code just
// saved is not the code running.
export interface ReloadErrorInfo {
  error: string;
  /** The binary is outside a declared ddcore range: another one has to be started. */
  version?: boolean;
}

export const reloadError = $state<{ current: ReloadErrorInfo | null }>({ current: null });

export function setReloadError(info: ReloadErrorInfo | null | undefined) {
  reloadError.current = info?.error ? { error: info.error, version: !!info.version } : null;
}
