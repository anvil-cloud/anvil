// Core accounts: the three accounts Org uses for its own org-wide jobs,
// known by their names. `anvil org init` writes all three in Security.
// Design: contributing/design/org/05-accounts.md (Core accounts).
import type { PlannedAccount } from './plan';

export type CoreAccount = 'emergency' | 'logArchive' | 'audit';

/** The name each core account must have, and what Org uses it for. */
export const coreAccountNames: Record<CoreAccount, { name: string; job: string }> = {
  emergency: { name: 'emergency', job: "break glass only: locked down, nothing else can exist in it" },
  logArchive: { name: 'log-archive', job: "every account's logs, where nobody can delete them" },
  audit: { name: 'audit', job: 'the security services, alerts and notifications' },
};

/** The OU every core account lives in. */
export const coreOu = 'Security';

/**
 * Marks core accounts by name and checks them. Core accounts are only
 * required once Org creates accounts: an org that only imports has none.
 */
export function markCoreAccounts(planned: PlannedAccount[]): void {
  const byName = new Map(planned.map((a) => [a.name, a]));
  for (const [core, { name }] of Object.entries(coreAccountNames) as [CoreAccount, { name: string }][]) {
    const a = byName.get(name);
    if (a === undefined) continue;
    if (a.ou !== coreOu) {
      throw new Error(
        `Account '${name}' is a core account (Org uses it for ${coreAccountNames[core].job}), so it must be in ${coreOu}. ` +
          `Move its block into ${coreOu}'s accounts, or give a different account this name.`
      );
    }
    if (a.kind !== 'create') {
      throw new Error(
        `Account '${name}' is a core account, so Org must create it: nothing else may already be running in it. ` +
          `Drop import from '${name}', or rename the imported account (e.g. '${name}-old').`
      );
    }
    if (a.renamedFrom !== undefined) {
      throw new Error(`Account '${name}': core accounts can't be renamed into. Drop renamedFrom, or give the account another name.`);
    }
    a.core = core;
  }
  for (const a of planned) {
    const lost = Object.values(coreAccountNames).find((c) => c.name === a.renamedFrom);
    if (lost !== undefined) {
      throw new Error(`Account '${a.name}' is renamedFrom '${a.renamedFrom}', a core account. Core accounts keep their names; drop renamedFrom.`);
    }
  }

  if (!planned.some((a) => a.kind === 'create')) return;
  const missing = (Object.values(coreAccountNames)).filter((c) => !byName.has(c.name));
  if (missing.length > 0) {
    const lines = missing.map((c) => `      '${c.name}': { enable: true },   // ${c.job}`).join('\n');
    throw new Error(
      `Org creates accounts, so it needs its core accounts in ${coreOu}. Add to ${coreOu}'s accounts:\n${lines}`
    );
  }
}

/** The planned account for a core job, if written. */
export function coreAccount(planned: PlannedAccount[], core: CoreAccount): PlannedAccount | undefined {
  return planned.find((a) => a.core === core);
}
