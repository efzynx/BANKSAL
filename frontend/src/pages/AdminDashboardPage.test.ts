import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import AdminDashboardPage from './AdminDashboardPage.svelte';
import { session } from '../lib/session.svelte';
import { setLang } from '../lib/i18n.svelte';

describe('AdminDashboardPage global playback & live stats', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.useFakeTimers();
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    window.localStorage.clear();
    setLang('en');
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 1, username: 'owner', display: 'Owner', role: 'owner' };
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function mockDashboard() {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith('/api/v1/events')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              events: [
                { id: 1, at_unix: 1735000000, at: '28 Dec 2026, 10:00', kind: 'Account created', tone: 'success', detail: 'alice', actor: 'owner' },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            keys: { total: 2, active: 2, revoked: 0, expired: 0 },
            today: { day: '2026-12-28', tracks: 5, unique_ips: 1, budget_used: 100, budget_total: 1000, budget_pct: 10 },
            limits: { days: 30, tracks_per_ip: 120, max_per_key: 60, budget_gb: 20, budget_bytes: 20000, slots: 3, keys_per_hour: 5 },
            series: [{ label: 'Mon', value: 5, bar: 100, tone: 'primary', today: true }],
            peak: 5,
            has_traffic: true,
            top_ips: [],
            uptime: '2h 10m',
            playback: {
              period: 'week',
              total_plays: 42,
              today_plays: 8,
              addon_tracks_today: 5,
              combined_today: 13,
              total_listen_ms: 90 * 60 * 1000,
              today_listen_ms: 25 * 60 * 1000,
              today_active_users: 2,
              unique_tracks: 12,
              unique_artists: 5,
              unique_albums: 4,
              unique_listeners: 3,
              global_plays: 35,
              global_listen_ms: 75 * 60 * 1000,
              vault_plays: 7,
              vault_listen_ms: 15 * 60 * 1000,
              hires_plays: 21,
              lossless_plays: 35,
              hires_pct: 50,
              lossless_pct: 83,
              peak_hour: 21,
              peak_hour_plays: 9,
              top_album: 'Night Drive',
              top_album_artist: 'Synthwave Co',
              top_album_plays: 12,
              top_artists: [{ artist: 'Synthwave Co', plays: 12, ratio: 1 }],
              top_albums: [{ album: 'Night Drive', artist: 'Synthwave Co', plays: 12, listen_ms: 40 * 60 * 1000, ratio: 1 }],
              top_songs: [{ id: 't1', title: 'Midnight Highway', artist: 'Synthwave Co', album: 'Night Drive', codec: 'flac', bit_depth: 24, sample_rate: 96000, plays: 10 }],
              sources: [
                { source: 'desktop', plays: 25, listen_ms: 55 * 60 * 1000, users: 2, ratio: 1 },
                { source: 'addon', plays: 5, listen_ms: 0, users: 1, ratio: 0.2 },
              ],
              series: [{ key: '2026-12-28', label: 'Mon', plays: 8, listen_ms: 25 * 60 * 1000, hires_plays: 4, hires_listen_ms: 12 * 60 * 1000 }],
              live: {
                active_streams: 1,
                active_users: 1,
                active_listeners: [
                  { user_id: 2, username: 'alice', display_name: 'Alice', source_client: 'desktop', last_active_at: Math.floor(Date.now() / 1000), track_title: 'Midnight Highway', track_artist: 'Synthwave Co', active_stream: true },
                ],
                history: [
                  { at_unix: Math.floor(Date.now() / 1000) - 50 * 60, active_users: 1, active_streams: 1 },
                  { at_unix: Math.floor(Date.now() / 1000) - 10 * 60, active_users: 2, active_streams: 2 },
                  { at_unix: Math.floor(Date.now() / 1000) - 2 * 60, active_users: 1, active_streams: 1 },
                ],
                window_seconds: 300,
                updated_at: Math.floor(Date.now() / 1000),
              },
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );
    });
  }

  it('renders global playback stats, live listener trend chart, inner activity scroll, and auto-refreshes every 60s', async () => {
    mockDashboard();
    render(AdminDashboardPage);

    expect(await screen.findByText('Live Listener Trend')).toBeInTheDocument();
    expect(document.querySelector('.live-chart-svg')).toBeInTheDocument();
    expect(screen.getByText('60 min window')).toBeInTheDocument();
    const dots = Array.from(document.querySelectorAll('.live-dot-users'));
    expect(dots).toHaveLength(3);
    const xs = dots.map((d) => Number(d.getAttribute('cx')));
    expect(xs[1] - xs[0]).toBeGreaterThan((xs[2] - xs[1]) * 3);
    expect(screen.queryByText('Alice')).not.toBeInTheDocument();
    expect(screen.getAllByText('Midnight Highway').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('Synthwave Co').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('Night Drive').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('Desktop Player').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('BitChord Addon')).toBeInTheDocument();
    expect(screen.getByText('Plays Today')).toBeInTheDocument();
    expect(screen.queryByText('Combined Today')).not.toBeInTheDocument();
    expect(screen.getByText(/quota-booked/)).toBeInTheDocument();
    expect(document.querySelector('.event-scroll-wrap')).toBeInTheDocument();

    const callsBefore = fetchMock.mock.calls.length;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fetchMock.mock.calls.length).toBeGreaterThan(callsBefore);
  });
});
