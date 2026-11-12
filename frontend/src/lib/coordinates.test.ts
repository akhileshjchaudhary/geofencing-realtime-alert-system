import { describe, expect, it } from 'vitest';
import { appendPoint, closeRing, countCorners, openRing, parseCoordinates, removeLastPoint } from './coordinates';

describe('parseCoordinates', () => {
  it('treats blank text as no points', () => {
    expect(parseCoordinates('  \n ')).toEqual({ points: [], error: null });
  });

  it('reads comma or space separated lines', () => {
    expect(parseCoordinates('37.77, -122.41\n37.78 -122.42\n\n').points).toEqual([
      [37.77, -122.41],
      [37.78, -122.42],
    ]);
  });

  it('reads a JSON array', () => {
    expect(parseCoordinates('[[1, 2], [3, 4]]').points).toEqual([
      [1, 2],
      [3, 4],
    ]);
  });

  it('names the line that is malformed', () => {
    expect(parseCoordinates('1, 2\nnonsense').error).toContain('Line 2');
    expect(parseCoordinates('1, 2, 3').error).toContain('Line 1');
  });

  it('rejects out of range values', () => {
    expect(parseCoordinates('91, 0').error).toContain('latitude');
    expect(parseCoordinates('[[0, 181]]').error).toContain('Point 1');
  });

  it('rejects malformed JSON pairs', () => {
    expect(parseCoordinates('[[1, 2').error).toContain('JSON');
    expect(parseCoordinates('[[1, "2"]]').error).toContain('Point 1');
    expect(parseCoordinates('[[1, 2, 3]]').error).toContain('Point 1');
  });
});

describe('rings', () => {
  it('closes an open ring and leaves a closed one alone', () => {
    expect(
      closeRing([
        [0, 0],
        [1, 1],
      ]),
    ).toEqual([
      [0, 0],
      [1, 1],
      [0, 0],
    ]);
    const closed: [number, number][] = [
      [0, 0],
      [1, 1],
      [0, 0],
    ];
    expect(closeRing(closed)).toBe(closed);
  });

  it('removes only a repeated closing point', () => {
    expect(
      openRing([
        [0, 0],
        [1, 1],
        [0, 0],
      ]),
    ).toEqual([
      [0, 0],
      [1, 1],
    ]);
    expect(openRing([[0, 0]])).toEqual([[0, 0]]);
  });

  it('counts distinct corners', () => {
    expect(
      countCorners([
        [0, 0],
        [1, 1],
        [0, 0],
      ]),
    ).toBe(2);
  });
});

describe('editing the text', () => {
  it('appends before the closing point and rounds', () => {
    expect(appendPoint('0, 0\n1, 1\n0, 0', [2.123456789, 2])).toBe('0, 0\n1, 1\n2.123457, 2');
  });

  it('keeps text it cannot parse', () => {
    expect(appendPoint('oops', [1, 1])).toBe('oops');
    expect(removeLastPoint('oops')).toBe('oops');
  });

  it('removes the last corner', () => {
    expect(removeLastPoint('0, 0\n1, 1')).toBe('0, 0');
    expect(removeLastPoint('')).toBe('');
  });
});
