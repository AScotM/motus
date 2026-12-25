// Motus — actual locally recorded history. SPDX-License-Identifier: GPL-3.0-only
import { timeLabel, formatNumber, parseDate } from './data.js';

const series = [
    { key: 'mean_vehicles', color: '#d3e2f0' },
    { key: 'mean_buses', color: '#e5b46d' },
    { key: 'mean_trolleybuses', color: '#68c5b9' },
];

export function splitSeries(points, key, bucketSeconds) {
    const segments = [];
    let last = null,
        segment = [];
    for (const point of points) {
        const timestamp = parseDate(point.time);
        if (timestamp === null || !Number.isFinite(point[key])) {
            if (segment.length) segments.push(segment);
            segment = [];
            last = null;
            continue;
        }
        if (last !== null && timestamp - last > bucketSeconds * 1000 * 1.01) {
            if (segment.length) segments.push(segment);
            segment = [];
        }
        segment.push({ time: timestamp, value: point[key] });
        last = timestamp;
    }
    if (segment.length) segments.push(segment);
    return segments;
}
export function maxAxis(points) {
    const max = points.reduce(
        (largest, point) =>
            Math.max(largest, point.mean_vehicles ?? 0, point.mean_buses ?? 0, point.mean_trolleybuses ?? 0),
        0,
    );
    const step = Math.max(1, Math.pow(10, Math.floor(Math.log10(Math.max(1, max / 4)))));
    const ceiling = Math.ceil(max / (step * 4)) * step * 4;
    return Math.max(4, ceiling);
}
export function drawHistory(ctx, width, height, history) {
    ctx.clearRect(0, 0, width, height);
    if (width < 130 || height < 75) return;
    ctx.fillStyle = '#9aafbe';
    ctx.font = '10px ui-monospace, monospace';
    if (!history?.points?.length) {
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.fillText('No recorded observations in this window', width / 2, height / 2);
        return;
    }
    const minTime = parseDate(history.from),
        maxTime = parseDate(history.to);
    if (minTime === null || maxTime === null || maxTime <= minTime) return;
    const left = 45,
        right = width - 15,
        top = 12,
        bottom = height - 25;
    const max = maxAxis(history.points);
    const px = (time) =>
        left + Math.max(0, Math.min(1, (time - minTime) / (maxTime - minTime))) * (right - left);
    const py = (value) => bottom - (value / max) * (bottom - top);
    ctx.strokeStyle = '#2a3845';
    ctx.lineWidth = 1;
    ctx.textBaseline = 'middle';
    ctx.textAlign = 'right';
    for (let i = 0; i <= 4; i++) {
        const value = (max * i) / 4,
            y = py(value);
        ctx.beginPath();
        ctx.moveTo(left, y);
        ctx.lineTo(right, y);
        ctx.stroke();
        ctx.fillText(String(value), left - 7, y);
    }
    const divisions = width < 400 ? 2 : 4;
    ctx.textBaseline = 'top';
    for (let i = 0; i <= divisions; i++) {
        const t = minTime + ((maxTime - minTime) * i) / divisions,
            x = px(t);
        ctx.beginPath();
        ctx.moveTo(x, top);
        ctx.lineTo(x, bottom);
        ctx.stroke();
        ctx.textAlign = i === divisions ? 'right' : i === 0 ? 'left' : 'center';
        ctx.fillText(timeLabel(t).slice(0, 5), x, bottom + 7);
    }
    ctx.save();
    ctx.beginPath();
    ctx.rect(left - 3, top - 3, right - left + 6, bottom - top + 6);
    ctx.clip();
    for (const { key, color } of series) {
        ctx.strokeStyle = color;
        ctx.fillStyle = color;
        ctx.lineWidth = 1.6;
        for (const segment of splitSeries(history.points, key, history.bucket_seconds)) {
            if (segment.length === 1) {
                const p = segment[0];
                ctx.beginPath();
                ctx.arc(px(p.time), py(p.value), 2.6, 0, Math.PI * 2);
                ctx.fill();
                continue;
            }
            ctx.beginPath();
            segment.forEach((point, index) => {
                if (index === 0) ctx.moveTo(px(point.time), py(point.value));
                else ctx.lineTo(px(point.time), py(point.value));
            });
            ctx.stroke();
        }
    }
    ctx.restore();
}
export function historySummary(history) {
    const points = history?.points ?? [];
    if (!points.length)
        return 'No recorded observations in this window. Data appears as fresh samples arrive.';
    const count = points.reduce((n, point) => n + point.observations, 0);
    const last = points.at(-1);
    return (
        count +
        ' stored observations in ' +
        points.length +
        ' time buckets. Latest bucket: ' +
        formatNumber(last.mean_vehicles, 1) +
        ' mean fresh vehicles. Missing intervals remain blank; times are Europe/Vilnius.'
    );
}
export class HistoryChart {
    constructor(canvas, summary) {
        this.canvas = canvas;
        this.summary = summary;
        this.history = null;
        try {
            this.ctx = canvas.getContext('2d');
        } catch {
            this.ctx = null;
        }
        if (this.ctx && 'ResizeObserver' in globalThis) {
            this.observer = new ResizeObserver(() => this.draw());
            this.observer.observe(canvas.parentElement);
        } else if (this.ctx) globalThis.addEventListener('resize', () => this.draw());
    }
    update(history) {
        this.history = history;
        this.summary.textContent = historySummary(history);
        this.draw();
    }
    draw() {
        if (!this.ctx) return;
        const { width, height } = this.canvas.getBoundingClientRect();
        if (width <= 0 || height <= 0) return;
        const ratio = Math.min(3, globalThis.devicePixelRatio || 1);
        const w = Math.round(width * ratio),
            h = Math.round(height * ratio);
        if (this.canvas.width !== w) this.canvas.width = w;
        if (this.canvas.height !== h) this.canvas.height = h;
        this.ctx.setTransform(w / width, 0, 0, h / height, 0, 0);
        drawHistory(this.ctx, width, height, this.history);
    }
}
