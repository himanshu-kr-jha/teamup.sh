import { describe, expect, it } from 'vitest';
import { reportsRedirect } from './TasksPage';

// Choice D (29 December 2026): the dashboards moved to /tasks/reports, and the
// old addresses still land where they meant.
describe('old task addresses', () => {
  it('sends a report tab to the reports, keeping what else it said', () => {
    expect(reportsRedirect('?tab=scrum&team=t1')).toBe('/tasks/reports?tab=scrum&team=t1');
    expect(reportsRedirect('?tab=contribution&person=p1')).toBe('/tasks/reports?tab=contribution&person=p1');
    expect(reportsRedirect('?tab=overview')).toBe('/tasks/reports?tab=overview');
  });

  it('sends the Board tab to the board', () => {
    expect(reportsRedirect('?tab=board')).toBe('/tasks');
    expect(reportsRedirect('?tab=board&scope=mine')).toBe('/tasks?scope=mine');
  });

  it('leaves the board’s own address alone', () => {
    expect(reportsRedirect('')).toBeNull();
    expect(reportsRedirect('?view=mine&projects=PHO')).toBeNull();
  });
});
