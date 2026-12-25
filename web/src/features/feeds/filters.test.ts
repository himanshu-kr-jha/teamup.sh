import { describe, expect, it } from 'vitest';
import { emptyFilters, filterSummary, isFiltered, parseList, sameFilters } from './filters';

describe('filterSummary', () => {
  it('is empty with no filters', () => {
    expect(filterSummary(emptyFilters)).toBe('');
    expect(isFiltered(emptyFilters)).toBe(false);
  });
  it('says failures and an environment plainly', () => {
    expect(filterSummary({ ...emptyFilters, failuresOnly: true, environments: ['production'] })).toBe(
      'Only failures, only production'
    );
  });
  it('lists several entries and the branches and projects', () => {
    expect(
      filterSummary({
        failuresOnly: false,
        environments: ['staging', 'qa', 'production'],
        projects: ['billing-api'],
        branches: ['main', 'release/*'],
      })
    ).toBe('Only staging, qa and production, projects billing-api, branches main and release/*');
  });
  it('starts a sentence with branches too', () => {
    expect(filterSummary({ ...emptyFilters, branches: ['main'] })).toBe('Branches main');
  });
});

describe('parseList', () => {
  it('splits on commas and lines, trims, drops empties and repeats', () => {
    expect(parseList(' main, release/* \n\nMain,  ,hotfix')).toEqual(['main', 'release/*', 'hotfix']);
  });
});

describe('sameFilters', () => {
  it('ignores order', () => {
    const a = { ...emptyFilters, branches: ['a', 'b'] };
    expect(sameFilters(a, { ...emptyFilters, branches: ['b', 'a'] })).toBe(true);
    expect(sameFilters(a, emptyFilters)).toBe(false);
  });
});
