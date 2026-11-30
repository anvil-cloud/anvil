// createAccounts: brings planned accounts under Org. Neither resource ever
// closes or removes an account on delete:
// - OrgAccount creates the account; on delete it's moved to Suspended,
//   tagged anvil:lifecycle=suspended and released.
// - OrgImportedAccount brings in an existing one; on delete it's released.
import * as pulumi from '@pulumi/pulumi';
import { OrgAccount } from '../../aws/orgAccount';
import { OrgImportedAccount } from '../../aws/orgImportedAccount';
import { PlannedAccount } from './plan';

/** Each account's id by name, plus the emergency account's id for break glass. */
export interface CreatedAccounts {
  ids: Record<string, pulumi.Output<string>>;
  emergencyAccountId?: pulumi.Output<string>;
}

export function createAccounts(
  planned: PlannedAccount[],
  ouIds: Record<string, pulumi.Output<string>>,
  orgName: string,
  defaultTags: Record<string, string>,
  deployerArns: string[]
): CreatedAccounts {
  const ids: Record<string, pulumi.Output<string>> = {};
  let emergencyAccountId: pulumi.Output<string> | undefined;
  // The emergency account first: every other account's break-glass role trusts it.
  const ordered = [...planned].sort((a, b) => Number(b.core === 'emergency') - Number(a.core === 'emergency'));
  for (const a of ordered) {
    const opts: pulumi.CustomResourceOptions = a.renamedFrom ? { aliases: [{ name: a.renamedFrom }] } : {};
    const tags = { ...defaultTags, ...a.tags };
    if (a.kind === 'create') {
      const home = a.core === 'emergency';
      const account = new OrgAccount(
        a.name,
        {
          name: a.name,
          email: a.email!,
          ouId: ouIds[a.ou],
          suspendedOuId: ouIds['Suspended'],
          orgName,
          tags,
          deployerArns,
          ...(home ? { breakGlassHome: true } : emergencyAccountId ? { emergencyAccountId } : {}),
        },
        opts
      );
      ids[a.name] = account.accountId;
      if (home) emergencyAccountId = account.accountId;
      continue;
    }
    const account = new OrgImportedAccount(
      a.name,
      {
        accountId: a.accountId!,
        ouId: ouIds[a.ou],
        orgName,
        tags,
        bootstrap: a.bootstrap,
        deployerArns: a.bootstrap ? deployerArns : [],
      },
      opts
    );
    ids[a.name] = account.accountId;
  }
  return { ids, emergencyAccountId };
}
