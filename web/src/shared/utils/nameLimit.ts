/**
 * "At most N characters." once a name, tidied as the server tidies it (outer
 * spaces gone, runs of spaces made one), is past the limit; otherwise "".
 * The numbers match the server's, so a form says so as the limit is passed
 * instead of after it has been sent.
 */
export function limitProblem(name: string, limit: number): string {
  return [...name.trim().replace(/\s+/g, ' ')].length > limit ? `At most ${limit} characters.` : '';
}
