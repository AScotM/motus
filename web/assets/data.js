// Motus — pure presentation helpers. SPDX-License-Identifier: GPL-3.0-only
export const modeLabel = { bus: 'Bus', trolleybus: 'Trolleybus', other: 'Other' };
export const modeColor = { bus: '#e5b46d', trolleybus: '#68c5b9', other: '#a4b8e3', stale: '#929eaa' };
export const routeKey = (vehicle) => vehicle.mode + ':' + vehicle.route;
export const formatNumber = (value, digits = 0) =>
    Number.isFinite(value)
        ? value.toLocaleString('en-GB', { minimumFractionDigits: digits, maximumFractionDigits: digits })
        : '—';
const localTime = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'Europe/Vilnius',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
});
const localFull = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'Europe/Vilnius',
    day: '2-digit',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
});
export function parseDate(value) {
    if (!value) return null;
    const timestamp = Date.parse(value);
    return Number.isFinite(timestamp) ? timestamp : null;
}
export function timeLabel(value, full = false) {
    const timestamp = typeof value === 'number' ? value : parseDate(value);
    return timestamp === null || !Number.isFinite(timestamp)
        ? '—'
        : (full ? localFull : localTime).format(timestamp);
}
export function ageLabel(value, now) {
    const timestamp = parseDate(value);
    if (timestamp === null) return 'Unknown';
    const seconds = Math.round((now - timestamp) / 1000);
    if (seconds < 0) return 'Clock +' + -seconds + 's';
    if (seconds < 60) return seconds + 's ago';
    if (seconds < 3600) return Math.floor(seconds / 60) + 'm ' + (seconds % 60) + 's ago';
    return Math.floor(seconds / 3600) + 'h ago';
}
export function freshAt(vehicle, now, staleAfter = 120) {
    const timestamp = parseDate(vehicle.measured_at);
    if (timestamp === null || !vehicle.fresh) return false;
    const seconds = (now - timestamp) / 1000;
    return seconds >= -30 && seconds <= staleAfter;
}
export function deviationLabel(value) {
    if (!Number.isFinite(value)) return '—';
    return (value > 0 ? '+' : '') + value + ' s';
}
export function filterVehicles(vehicles, filters, now, staleAfter) {
    const query = filters.search.trim().toLocaleLowerCase('lt');
    return vehicles
        .filter((vehicle) => {
            if (filters.mode !== 'all' && filters.mode !== vehicle.mode) return false;
            if (filters.route !== 'all' && filters.route !== routeKey(vehicle)) return false;
            if (filters.freshOnly && !freshAt(vehicle, now, staleAfter)) return false;
            if (
                query &&
                ![
                    vehicle.fleet_number,
                    vehicle.route,
                    vehicle.destination,
                    vehicle.route_name,
                    vehicle.vehicle_type,
                ].some((value) =>
                    String(value ?? '')
                        .toLocaleLowerCase('lt')
                        .includes(query),
                )
            )
                return false;
            return true;
        })
        .sort(
            (a, b) =>
                a.mode.localeCompare(b.mode) ||
                a.route.localeCompare(b.route, 'lt', { numeric: true }) ||
                a.fleet_number.localeCompare(b.fleet_number, 'lt', { numeric: true }),
        );
}

export function routeChoices(vehicles, network, mode) {
    const choices = new Map();
    for (const route of network?.routes ?? []) {
        if (mode === 'all' || mode === route.mode) {
            const key = route.mode + ':' + route.short_name;
            choices.set(key, { key, mode: route.mode, route: route.short_name });
        }
    }
    for (const vehicle of vehicles) {
        if (mode === 'all' || mode === vehicle.mode) {
            const key = routeKey(vehicle);
            choices.set(key, { key, mode: vehicle.mode, route: vehicle.route });
        }
    }
    return [...choices.values()].sort(
        (a, b) => a.mode.localeCompare(b.mode) || a.route.localeCompare(b.route, 'lt', { numeric: true }),
    );
}

export function pageOf(values, requested, size = 25) {
    const pages = Math.max(1, Math.ceil(values.length / size));
    const page = Math.max(0, Math.min(requested, pages - 1));
    return {
        page,
        pages,
        total: values.length,
        start: page * size,
        items: values.slice(page * size, (page + 1) * size),
    };
}

export async function fetchJSON(url, { timeout = 20000, fetcher = fetch } = {}) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeout);
    try {
        const response = await fetcher(url, {
            cache: 'no-store',
            signal: controller.signal,
            headers: { Accept: 'application/json' },
        });
        if (!response.ok) throw new Error('HTTP ' + response.status);
        return await response.json();
    } finally {
        clearTimeout(timer);
    }
}
