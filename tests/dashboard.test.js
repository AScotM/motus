import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
    filterVehicles,
    routeChoices,
    pageOf,
    freshAt,
    ageLabel,
    deviationLabel,
    timeLabel,
    fetchJSON,
} from '../web/assets/data.js';
import { shapeSelection, popupContent } from '../web/assets/map.js';
import { splitSeries, maxAxis, historySummary, drawHistory } from '../web/assets/chart.js';

const base = '2026-12-25T15:00:00Z',
    now = Date.parse(base) + 10000;
const vehicles = [
    {
        id: 'fixture1',
        mode: 'bus',
        route: '9',
        fleet_number: 'fixture1',
        destination: 'Test destination',
        fresh: true,
        measured_at: base,
    },
    {
        id: 'fixture2',
        mode: 'trolleybus',
        route: '9',
        fleet_number: 'fixture2',
        destination: 'Other destination',
        fresh: true,
        measured_at: base,
    },
    { id: 'fixture3', mode: 'bus', route: '10', fleet_number: 'fixture3', fresh: false, measured_at: base },
];
const filters = { mode: 'all', route: 'all', search: '', freshOnly: true };
const network = {
    routes: [
        { id: 'r1', mode: 'bus', short_name: '9' },
        { id: 'r2', mode: 'trolleybus', short_name: '9' },
    ],
    shapes: [
        { id: 's1', route_ids: ['r1'] },
        { id: 's2', route_ids: ['r2'] },
    ],
};

test('fresh filter distinguishes modes and route identity', () => {
    assert.equal(filterVehicles(vehicles, filters, now, 120).length, 2);
    assert.deepEqual(
        filterVehicles(vehicles, { ...filters, route: 'bus:9' }, now, 120).map((v) => v.id),
        ['fixture1'],
    );
    assert.equal(filterVehicles(vehicles, { ...filters, mode: 'trolleybus' }, now, 120).length, 1);
});
test('stale/unknown values and elapsed observation age', () => {
    assert(freshAt(vehicles[0], now, 120));
    assert(!freshAt(vehicles[0], now + 130000, 120));
    assert(!freshAt({ ...vehicles[0], measured_at: null }, now, 120));
    assert.equal(ageLabel(base, now), '10s ago');
    assert.equal(ageLabel(null, now), 'Unknown');
});
test('search combines route and freshness filters', () => {
    assert.deepEqual(
        filterVehicles(vehicles, { ...filters, search: 'TEST DEST' }, now, 120).map((x) => x.id),
        ['fixture1'],
    );
    assert.equal(filterVehicles(vehicles, { ...filters, freshOnly: false }, now, 120).length, 3);
});
test('choices deduplicate static and actual route identity', () => {
    assert.deepEqual(
        routeChoices(vehicles, network, 'bus').map((x) => x.key),
        ['bus:9', 'bus:10'],
    );
});
test('pagination clamps after filter changes', () => {
    assert.equal(pageOf(Array(60).fill(1), 5).page, 2);
    assert.equal(pageOf([], 5).page, 0);
    assert.equal(pageOf(Array(60).fill(1), 2).items.length, 10);
});
test('deviation is signed, absent values are not manufactured', () => {
    assert.equal(deviationLabel(0), '0 s');
    assert.equal(deviationLabel(-5), '-5 s');
    assert.equal(deviationLabel(5), '+5 s');
    assert.equal(deviationLabel(null), '—');
    assert.equal(timeLabel(base), '17:00:00');
});
test('geometry filters preserve mode distinctions', () => {
    assert.deepEqual(
        shapeSelection(network, { ...filters, route: 'trolleybus:9' }).map((s) => s.id),
        ['s2'],
    );
    assert.equal(shapeSelection(null, filters).length, 0);
});
test('popup content remains text rather than HTML', () => {
    const doc = {
        createElement(tag) {
            return {
                tag,
                children: [],
                append(child) {
                    this.children.push(child);
                },
            };
        },
    };
    const popup = popupContent(doc, '<script>', ['<img src=x>']);
    assert.equal(popup.children[0].textContent, '<script>');
    assert.equal(popup.children[1].textContent, '<img src=x>');
});
const history = {
    from: '2026-12-25T14:00:00Z',
    to: '2026-12-25T15:05:00Z',
    bucket_seconds: 60,
    points: [
        {
            time: '2026-12-25T15:01:00Z',
            observations: 2,
            mean_vehicles: 18,
            mean_buses: 10,
            mean_trolleybuses: 8,
        },
        {
            time: '2026-12-25T15:02:00Z',
            observations: 1,
            mean_vehicles: 20,
            mean_buses: 11,
            mean_trolleybuses: 9,
        },
        {
            time: '2026-12-25T15:04:00Z',
            observations: 1,
            mean_vehicles: 19,
            mean_buses: 11,
            mean_trolleybuses: 8,
        },
    ],
};
test('history rendering breaks the line at missing intervals', () => {
    const series = splitSeries(history.points, 'mean_vehicles', 60);
    assert.deepEqual(
        series.map((x) => x.length),
        [2, 1],
    );
    assert(maxAxis(history.points) >= 20);
    assert.match(historySummary(history), /4 stored observations/);
});
test('empty history is displayed as unavailable rather than a zero chart', () => {
    assert.match(historySummary({ points: [] }), /No recorded observations/);
    const calls = [];
    const ctx = new Proxy(
        {},
        {
            get(o, k) {
                if (!(k in o)) o[k] = (...args) => calls.push([k, ...args]);
                return o[k];
            },
        },
    );
    drawHistory(ctx, 700, 180, { points: [] });
    assert(calls.some(([method, label]) => method === 'fillText' && label.includes('No recorded')));
    drawHistory(ctx, 700, 180, history);
    assert(calls.some(([method]) => method === 'arc'));
});
test('JSON fetch propagates HTTP failures', async () => {
    assert.deepEqual(
        await fetchJSON('fixture', { fetcher: async () => ({ ok: true, json: async () => ({ value: 1 }) }) }),
        { value: 1 },
    );
    await assert.rejects(
        fetchJSON('fixture', { fetcher: async () => ({ ok: false, status: 503 }) }),
        /HTTP 503/,
    );
});
test('HTML DOM IDs are unique and all controller bindings exist', () => {
    const html = readFileSync(new URL('../web/index.html', import.meta.url), 'utf8');
    const js = readFileSync(new URL('../web/assets/app.js', import.meta.url), 'utf8');
    const ids = [...html.matchAll(/\bid="([^"]+)"/g)].map((m) => m[1]);
    assert.equal(new Set(ids).size, ids.length);
    for (const re of [/\$\('([^']+)'\)/g, /setText\('([^']+)'/g]) {
        for (const m of js.matchAll(re)) assert(ids.includes(m[1]), 'missing ' + m[1]);
    }
});
