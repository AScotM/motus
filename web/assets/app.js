// Motus — dashboard controller. SPDX-License-Identifier: GPL-3.0-only
import {
    modeLabel,
    routeKey,
    formatNumber,
    timeLabel,
    ageLabel,
    freshAt,
    deviationLabel,
    filterVehicles,
    routeChoices,
    pageOf,
    fetchJSON,
    parseDate,
} from './data.js';
import { TransportMap } from './map.js';
import { HistoryChart } from './chart.js';

const pageSize = 25;
const $ = (id) => document.getElementById(id);
const setText = (id, value) => {
    $(id).textContent = String(value);
};
const create = (tag, cls = '', value = '') => {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (value !== '') node.textContent = String(value);
    return node;
};

class Motus {
    constructor() {
        this.state = null;
        this.network = null;
        this.networkRevision = '';
        this.networkLoadError = false;
        this.stateError = false;
        this.lastServerTime = Date.now();
        this.lastLocalTime = performance.now();
        this.page = 0;
        this.loading = false;
        this.historyLoading = false;
        this.historyDirty = false;
        this.chart = new HistoryChart($('history-chart'), $('history-summary'));
        this.map = new TransportMap($('map'));
        this.bind();
        this.refresh();
        this.refreshHistory();
        this.pollTimer = setInterval(() => {
            if (!document.hidden) this.refresh();
        }, 15000);
        this.historyTimer = setInterval(() => {
            if (!document.hidden) this.refreshHistory();
        }, 60000);
        this.clockTimer = setInterval(() => setText('clock', timeLabel(this.now()) + ' LT'), 1000);
    }

    now() {
        return this.lastServerTime + Math.max(0, performance.now() - this.lastLocalTime);
    }
    get staleAfter() {
        return this.state?.snapshot?.stale_after_seconds ?? 120;
    }
    get vehicles() {
        return this.state?.snapshot?.vehicles ?? [];
    }
    get filters() {
        return {
            search: $('search').value,
            mode: $('mode').value,
            route: $('route').value,
            freshOnly: $('fresh-only').checked,
            showShapes: $('show-shapes').checked,
            showStops: $('show-stops').checked,
        };
    }

    bind() {
        $('refresh').addEventListener('click', () => {
            this.refresh();
            this.refreshHistory();
        });
        $('fit-map').addEventListener('click', () => this.map.fit());
        $('hours').addEventListener('change', () => this.refreshHistory());
        $('mode').addEventListener('change', () => {
            this.page = 0;
            this.updateRouteOptions();
            this.renderVehicles();
        });
        for (const [id, event] of [
            ['search', 'input'],
            ['route', 'change'],
            ['fresh-only', 'change'],
            ['show-shapes', 'change'],
            ['show-stops', 'change'],
        ]) {
            $(id).addEventListener(event, () => {
                this.page = 0;
                this.renderVehicles();
            });
        }
        $('prev-page').addEventListener('click', () => {
            this.page--;
            this.renderVehicles();
        });
        $('next-page').addEventListener('click', () => {
            this.page++;
            this.renderVehicles();
        });
        $('json-export').addEventListener('click', () => this.exportJSON());
        $('csv-export').addEventListener('click', (event) => {
            if (!this.state?.snapshot || this.stateError) event.preventDefault();
        });
        document.addEventListener('visibilitychange', () => {
            if (!document.hidden) {
                this.refresh();
                this.refreshHistory();
            }
        });
    }

    async refresh() {
        if (this.loading) return;
        this.loading = true;
        $('refresh').disabled = true;
        try {
            const state = await fetchJSON('api/state');
            if (state.schema_version !== 1) throw new Error('Unsupported collector schema');
            this.state = state;
            this.lastServerTime = parseDate(state.server_time) ?? Date.now();
            this.lastLocalTime = performance.now();
            this.stateError = false;
            const revision = state.gtfs?.revision;
            if (revision && revision !== this.networkRevision) {
                try {
                    const result = await fetchJSON('api/network');
                    if (!result.network) throw new Error('Network geometry missing');
                    this.network = result.network;
                    this.networkRevision = result.gtfs.revision;
                    this.networkLoadError = false;
                    this.map.setNetwork(this.network);
                } catch {
                    this.networkLoadError = true;
                }
            }
        } catch {
            this.stateError = true;
        } finally {
            this.loading = false;
            $('refresh').disabled = false;
            this.render();
        }
    }

    async refreshHistory() {
        if (this.historyLoading) {
            this.historyDirty = true;
            return;
        }
        this.historyLoading = true;
        const hours = $('hours').value;
        try {
            const history = await fetchJSON('api/history?hours=' + encodeURIComponent(hours));
            if (hours !== $('hours').value) {
                this.historyDirty = true;
                return;
            }
            this.chart.update(history);
            const count = (history.points ?? []).reduce((total, point) => total + point.observations, 0);
            setText('history-count', count + ' recorded · ' + history.bucket_seconds + 's buckets');
        } catch {
            this.chart.update(null);
            setText(
                'history-summary',
                'Local history is currently unavailable. No replacement data has been generated.',
            );
            setText('history-count', 'Unavailable');
        } finally {
            this.historyLoading = false;
            if (this.historyDirty) {
                this.historyDirty = false;
                this.refreshHistory();
            }
        }
    }

    render() {
        const state = this.state,
            snapshot = state?.snapshot;
        const now = this.now();
        const badge = $('connection');
        let status = 'waiting',
            label = 'Waiting for GPS';
        if (this.stateError) {
            status = 'unavailable';
            label = 'Collector unavailable';
        } else if (state?.gps?.state === 'unavailable') {
            status = 'unavailable';
            label = 'Provider unavailable';
        } else if (snapshot) {
            status = snapshot.state;
            label =
                {
                    fresh: 'Fresh observations',
                    partial: 'Partial observations',
                    stale: 'Stale observations',
                    empty: 'No reports',
                }[status] ?? status;
        }
        badge.dataset.state = status;
        badge.querySelector('span').textContent = label;
        setText('clock', timeLabel(now) + ' LT');
        let notice = '';
        if (this.stateError)
            notice =
                'The local collector is unreachable. Any visible positions are from the last successful response, not current live data.';
        else if (state?.gps?.state === 'unavailable')
            notice =
                'The GPS provider could not be reached. The last successful report, if available, is retained with updated freshness.';
        else if (snapshot?.state === 'stale')
            notice = 'The provider responded, but none of its positions meets the freshness cutoff.';
        else if (snapshot?.state === 'empty')
            notice =
                'The provider returned no vehicle rows. This does not establish that no vehicles are operating.';
        if (this.networkLoadError) notice += (notice ? ' ' : '') + 'Route geometry could not be retrieved.';
        else if (state?.gtfs?.state === 'cached')
            notice += (notice ? ' ' : '') + 'The network uses the last available GTFS archive.';
        else if (state?.gtfs?.state === 'unavailable')
            notice +=
                (notice ? ' ' : '') +
                'GTFS route geometry is unavailable; vehicle reports can still be displayed.';
        if (state?.history?.state === 'unavailable')
            notice += (notice ? ' ' : '') + 'New history samples could not be saved.';
        $('notice').hidden = !notice;
        $('notice').textContent = notice;
        $('json-export').disabled = !snapshot;
        $('csv-export').classList.toggle('disabled', !snapshot || this.stateError);
        $('csv-export').setAttribute('aria-disabled', String(!snapshot || this.stateError));
        $('csv-export').tabIndex = snapshot && !this.stateError ? 0 : -1;
        if (!snapshot) setText('snapshot-note', 'Awaiting the first valid GPS report. No simulated data.');
        else
            setText(
                'snapshot-note',
                (this.stateError ? 'Cached response · ' : 'Provider received ') +
                    timeLabel(snapshot.received_at, true) +
                    ' Vilnius time · ' +
                    snapshot.metrics.reported +
                    ' reported positions',
            );
        this.renderMetrics(snapshot);
        this.renderStatus(state, snapshot);
        this.updateRouteOptions();
        this.renderVehicles();
    }

    renderMetrics(snapshot) {
        const m = snapshot?.metrics;
        // A disconnected collector must not claim cached gauges are live.
        const usable = m && !this.stateError && snapshot.state !== 'empty';
        setText('metric-fresh', usable ? formatNumber(m.fresh) : '—');
        setText(
            'metric-reported',
            m
                ? formatNumber(m.reported) + ' reports · ' + formatNumber(m.stale) + ' older at response'
                : 'No report received',
        );
        setText('metric-bus', usable ? formatNumber(m.bus) : '—');
        setText('metric-trolleybus', usable ? formatNumber(m.trolleybus) : '—');
        setText('metric-routes', usable ? formatNumber(m.active_routes) : '—');
        setText('metric-bus-detail', 'Fresh positions');
        setText('metric-trolley-detail', 'Fresh positions');
        setText(
            'metric-speed',
            usable && m.mean_speed_kph != null ? formatNumber(m.mean_speed_kph, 1) + ' km/h' : '—',
        );
        setText('speed-samples', usable ? m.speed_samples + ' speed measurements' : 'GPS measurements');
        setText(
            'metric-delay',
            usable && m.mean_abs_deviation_seconds != null
                ? formatNumber(m.mean_abs_deviation_seconds, 0) + ' s'
                : '—',
        );
        setText(
            'deviation-samples',
            usable ? m.deviation_samples + ' reported offsets' : 'Reported schedule offset',
        );
        const list = $('route-activity');
        if (!usable || !m.routes?.length) {
            list.replaceChildren(create('p', 'empty', 'No fresh route activity available.'));
            return;
        }
        const routes = m.routes.slice(0, 30),
            max = routes[0].vehicles;
        list.replaceChildren(
            ...routes.map((route) => {
                const button = create('button', 'route-item');
                button.type = 'button';
                button.setAttribute(
                    'aria-label',
                    'Filter ' + (modeLabel[route.mode] ?? route.mode) + ' route ' + route.route,
                );
                const label = create('span', 'route-id');
                label.append(create('i', 'legend-dot ' + route.mode), create('span', '', route.route));
                const bar = create('span', 'route-bar');
                const fill = create('i', route.mode);
                fill.style.width = (100 * route.vehicles) / max + '%';
                bar.append(fill);
                button.append(label, bar, create('span', '', route.vehicles));
                button.addEventListener('click', () => {
                    $('mode').value = route.mode;
                    this.updateRouteOptions();
                    $('route').value = routeKey(route);
                    this.page = 0;
                    this.renderVehicles();
                    this.map.fit();
                });
                return button;
            }),
        );
    }

    renderStatus(state, snapshot) {
        const status = $('gps-state');
        status.dataset.state = this.stateError ? 'unavailable' : (state?.gps?.state ?? 'waiting');
        status.textContent = this.stateError ? 'Unreachable' : (state?.gps?.state ?? 'Waiting');
        setText('retrieved', timeLabel(snapshot?.received_at, true));
        setText('measured', timeLabel(snapshot?.latest_measurement, true));
        setText('freshness', snapshot ? snapshot.stale_after_seconds + ' s' : '—');
        setText('stale-count', snapshot ? formatNumber(snapshot.metrics.stale) : '—');
        setText('data-quality', snapshot ? snapshot.rejected + ' / ' + snapshot.duplicates : '—');
        const gtfs = state?.gtfs;
        setText('gtfs-status', gtfs ? gtfs.state + ' · ' + timeLabel(gtfs.last_success, true) : '—');
        setText(
            'network-caption',
            this.network
                ? this.network.routes.length +
                      ' GTFS routes · ' +
                      this.network.stops.length +
                      ' stops · ' +
                      this.network.shapes.length +
                      ' shapes · no street basemap'
                : 'GTFS geography unavailable',
        );
    }

    updateRouteOptions() {
        const select = $('route'),
            previous = select.value || 'all';
        const choices = routeChoices(this.vehicles, this.network, $('mode').value);
        const signature = JSON.stringify(choices);
        if (signature === this.routeSignature) return;
        this.routeSignature = signature;
        const all = create('option', '', 'All routes');
        all.value = 'all';
        const options = choices.map((choice) => {
            const option = create(
                'option',
                '',
                '' + choice.route + ' · ' + (modeLabel[choice.mode] ?? choice.mode),
            );
            option.value = choice.key;
            return option;
        });
        select.replaceChildren(all, ...options);
        select.value = choices.some((choice) => choice.key === previous) ? previous : 'all';
    }

    renderVehicles() {
        const filters = this.filters,
            now = this.now();
        const visible = filterVehicles(this.vehicles, filters, now, this.staleAfter);
        this.map.renderGeometry(filters);
        this.map.renderVehicles(visible, now, this.staleAfter);
        const mapMessage = $('map-message');
        mapMessage.hidden = this.map.available && visible.length > 0;
        mapMessage.textContent = !this.map.available
            ? 'Map library unavailable'
            : this.state?.snapshot
              ? 'No positions match the current filters'
              : 'Awaiting provider data';
        setText('map-count', visible.length + ' displayed positions');
        setText(
            'vehicle-count',
            this.state?.snapshot
                ? visible.length + ' matching · ' + this.vehicles.length + ' reported'
                : 'No vehicle reports received',
        );
        const page = pageOf(visible, this.page, pageSize);
        this.page = page.page;
        $('prev-page').disabled = page.page === 0;
        $('next-page').disabled = page.page >= page.pages - 1;
        setText(
            'page-range',
            page.total
                ? page.start + 1 + '–' + (page.start + page.items.length) + ' of ' + page.total
                : '0 matching',
        );
        const tbody = $('vehicle-rows');
        if (!page.items.length) {
            const row = create('tr'),
                cell = create(
                    'td',
                    'empty',
                    this.state?.snapshot
                        ? 'No vehicles match the selected filters.'
                        : 'Awaiting provider data.',
                );
            cell.colSpan = 7;
            row.append(cell);
            tbody.replaceChildren(row);
            return;
        }
        tbody.replaceChildren(
            ...page.items.map((vehicle) => {
                const row = create('tr');
                const identity = create('td');
                const link = create('button', 'vehicle-link', vehicle.fleet_number);
                link.type = 'button';
                link.setAttribute('aria-label', 'Show vehicle ' + vehicle.fleet_number + ' on the map');
                link.disabled = !this.map.available;
                link.addEventListener('click', () => {
                    this.map.focus(vehicle.id);
                    $('network').scrollIntoView({ block: 'start', behavior: 'instant' });
                });
                identity.append(link, create('div', 'vehicle-mode', modeLabel[vehicle.mode] ?? vehicle.mode));
                const route = create('td');
                route.append(create('span', 'route-badge ' + vehicle.mode, vehicle.route));
                const current = freshAt(vehicle, now, this.staleAfter);
                const measurement = create('td', 'numeric', timeLabel(vehicle.measured_at));
                measurement.append(create('div', 'vehicle-mode', ageLabel(vehicle.measured_at, now)));
                const stateCell = create('td', 'status-text', current ? 'Fresh' : 'Stale / unknown');
                stateCell.dataset.state = current ? 'fresh' : 'stale';
                row.append(
                    identity,
                    route,
                    create('td', '', vehicle.destination || '—'),
                    create(
                        'td',
                        'numeric',
                        vehicle.speed_kph == null ? '—' : formatNumber(vehicle.speed_kph, 0) + ' km/h',
                    ),
                    create('td', 'numeric', deviationLabel(vehicle.deviation_seconds)),
                    measurement,
                    stateCell,
                );
                return row;
            }),
        );
    }

    exportJSON() {
        if (!this.state?.snapshot) return;
        const data = {
            ...this.state,
            exported_at: new Date().toISOString(),
            collector_reachable: !this.stateError,
        };
        const url = URL.createObjectURL(
            new Blob([JSON.stringify(data, null, 2) + '\n'], { type: 'application/json' }),
        );
        const link = create('a');
        link.href = url;
        link.download = 'motus-observations.json';
        document.body.append(link);
        link.click();
        link.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
    }
}

try {
    new Motus();
} catch (error) {
    const notice = $('notice');
    notice.hidden = false;
    notice.textContent =
        'The dashboard could not initialize. Check that the local assets are served correctly.';
    console.error('Motus initialization failed:', error);
}
