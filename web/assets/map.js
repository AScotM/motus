// Motus — real GTFS geometry and observed positions. SPDX-License-Identifier: GPL-3.0-only
import { modeColor, modeLabel, freshAt, ageLabel, deviationLabel, formatNumber, timeLabel } from './data.js';

export function shapeSelection(network, filters) {
    if (!network) return [];
    const routes = new Set(
        network.routes
            .filter(
                (route) =>
                    (filters.mode === 'all' || route.mode === filters.mode) &&
                    (filters.route === 'all' || route.mode + ':' + route.short_name === filters.route),
            )
            .map((route) => route.id),
    );
    return network.shapes.filter((shape) => shape.route_ids.some((id) => routes.has(id)));
}
export function popupContent(doc, title, lines) {
    const box = doc.createElement('div');
    const heading = doc.createElement('div');
    heading.className = 'map-popup-title';
    heading.textContent = title;
    box.append(heading);
    for (const line of lines) {
        const p = doc.createElement('div');
        p.className = 'map-popup-line';
        p.textContent = line;
        box.append(p);
    }
    return box;
}

export class TransportMap {
    constructor(container, doc = document, L = globalThis.L) {
        this.doc = doc;
        this.L = L;
        this.available = Boolean(L && container);
        this.markers = new Map();
        this.network = null;
        this.geometryKey = null;
        this.didFit = false;
        if (!this.available) return;
        this.map = L.map(container, {
            preferCanvas: true,
            minZoom: 8,
            maxZoom: 18,
            zoomSnap: 0.5,
            // No basemap tile requests: GTFS shapes supply all displayed geography.
            attributionControl: true,
            zoomControl: true,
            zoomAnimation: false,
        }).setView([54.6872, 25.2797], 11);
        this.map.attributionControl.setPrefix(false);
        this.map.attributionControl.addAttribution(
            'Data: <a href="https://judu.lt/atviri-duomenys/" target="_blank" rel="noopener noreferrer">JUDU</a> · GTFS geometry',
        );
        L.control.scale({ imperial: false }).addTo(this.map);
        this.shapes = L.layerGroup().addTo(this.map);
        this.stops = L.layerGroup().addTo(this.map);
        this.vehicles = L.layerGroup().addTo(this.map);
        if ('ResizeObserver' in globalThis) {
            this.resizeObserver = new ResizeObserver(() => this.map.invalidateSize({ pan: false }));
            this.resizeObserver.observe(container);
        }
    }

    setNetwork(network) {
        if (this.network !== network) {
            this.network = network;
            this.geometryKey = null;
        }
    }

    renderGeometry(filters) {
        if (!this.available) return;
        const key = [filters.mode, filters.route, filters.showShapes, filters.showStops].join('|');
        if (key === this.geometryKey) return;
        this.geometryKey = key;
        this.shapes.clearLayers();
        this.stops.clearLayers();
        if (!this.network) return;
        if (filters.showShapes) {
            const selection = shapeSelection(this.network, filters);
            for (const shape of selection) {
                this.L.polyline(shape.points, {
                    color: filters.route === 'all' ? '#536880' : '#89a7cb',
                    weight: filters.route === 'all' ? 1.15 : 2.8,
                    opacity: filters.route === 'all' ? 0.42 : 0.8,
                    interactive: false,
                    smoothFactor: 1.3,
                }).addTo(this.shapes);
            }
        }
        if (filters.showStops) {
            for (const stop of this.network.stops) {
                this.L.circleMarker([stop.lat, stop.lon], {
                    radius: 2.4,
                    weight: 0.6,
                    color: '#91a5b8',
                    fillColor: '#a5b8c9',
                    fillOpacity: 0.62,
                })
                    .bindPopup(popupContent(this.doc, stop.name, ['GTFS stop ' + stop.id]))
                    .addTo(this.stops);
            }
        }
    }

    renderVehicles(vehicles, now, staleAfter) {
        if (!this.available) return;
        const next = new Set();
        for (const vehicle of vehicles) {
            if (!Number.isFinite(vehicle.latitude) || !Number.isFinite(vehicle.longitude)) continue;
            const id = vehicle.id;
            next.add(id);
            const fresh = freshAt(vehicle, now, staleAfter);
            const color = fresh ? (modeColor[vehicle.mode] ?? modeColor.other) : modeColor.stale;
            const options = {
                radius: fresh ? 4.5 : 4,
                weight: fresh ? 1.2 : 1.1,
                color,
                fillColor: color,
                fillOpacity: fresh ? 0.91 : 0.18,
                dashArray: fresh ? null : '3 3',
            };
            const position = [vehicle.latitude, vehicle.longitude];
            const title =
                (modeLabel[vehicle.mode] ?? vehicle.mode) +
                ' ' +
                vehicle.route +
                ' · ' +
                vehicle.fleet_number;
            const content = popupContent(this.doc, title, [
                vehicle.destination || 'Destination not reported',
                'Speed: ' + (vehicle.speed_kph == null ? '—' : formatNumber(vehicle.speed_kph, 0) + ' km/h'),
                'Reported offset: ' + deviationLabel(vehicle.deviation_seconds),
                'Recorded: ' +
                    timeLabel(vehicle.measured_at, true) +
                    ' · ' +
                    ageLabel(vehicle.measured_at, now),
                fresh ? 'Fresh position' : 'Stale or unknown measurement',
            ]);
            if (this.markers.has(id)) {
                const marker = this.markers.get(id);
                marker.setLatLng(position).setStyle(options).setRadius(options.radius);
                marker.setPopupContent(content);
            } else {
                const marker = this.L.circleMarker(position, options).bindPopup(content).addTo(this.vehicles);
                this.markers.set(id, marker);
            }
        }
        for (const [id, marker] of this.markers) {
            if (!next.has(id)) {
                this.vehicles.removeLayer(marker);
                this.markers.delete(id);
            }
        }
        if (!this.didFit && (this.markers.size || this.network)) {
            this.fit();
            this.didFit = true;
        }
    }

    fit() {
        if (!this.available) return;
        const bounds = this.L.latLngBounds([]);
        for (const marker of this.markers.values()) bounds.extend(marker.getLatLng());
        if (!bounds.isValid()) {
            for (const shape of this.shapes.getLayers()) bounds.extend(shape.getBounds());
            for (const stop of this.stops.getLayers()) bounds.extend(stop.getLatLng());
        }
        if (bounds.isValid()) this.map.fitBounds(bounds, { padding: [22, 22], maxZoom: 13, animate: false });
        else this.map.setView([54.6872, 25.2797], 11, { animate: false });
    }

    focus(id) {
        const marker = this.markers.get(id);
        if (!this.available || !marker) return;
        this.map.setView(marker.getLatLng(), Math.max(this.map.getZoom(), 13), { animate: false });
        marker.openPopup();
    }
}
