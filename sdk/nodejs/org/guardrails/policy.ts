// Turns rules into an SCP document, checked against AWS's size limit and
// minified on upload (the API counts the document exactly as sent).
import { Rule, RuleContext } from './rules/rule';

/** AWS: an SCP is at most 10,240 characters (5,120 before May 2026). */
export const maxScpSize = 10240;

export function policyDocument(name: string, rules: Rule[], ctx: RuleContext): string {
  const doc = JSON.stringify({ Version: '2012-10-17', Statement: rules.flatMap((r) => r.statements(ctx)) });
  if (doc.length > maxScpSize) {
    const which = rules.map((r) => r.name).join(', ');
    const fix = rules.some((r) => r.policy !== undefined)
      ? `Shorten its config (${which}).`
      : 'This is an Anvil bug: please report it.';
    throw new Error(`SCP ${name} (${which}) is ${doc.length} characters; AWS allows ${maxScpSize}. ${fix}`);
  }
  return doc;
}
