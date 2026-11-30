import { Rule } from './rule';

/** Member accounts can't turn regions on or off, so no unwatched region appears. */
export const denyRegionOptIn: Rule = {
  name: 'denyRegionOptIn',
  target: 'root',
  blocks: 'member accounts enabling or disabling regions',
  statements: () => [
    {
      Sid: 'DenyRegionOptIn',
      Effect: 'Deny',
      Action: ['account:EnableRegion', 'account:DisableRegion'],
      Resource: '*',
    },
  ],
};
