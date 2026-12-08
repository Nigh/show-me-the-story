<script>
  import { onMount, onDestroy } from 'svelte';
  import { api } from '../lib/api.js';
  import { settings } from '../lib/stores.js';
  import { t, uiLocale } from '../lib/i18n/index.js';
  import { layoutParams, fitTransform, kineticEnergy, cameraFrame } from '../lib/forceGraphLayout.js';
  import { arrangeEdgeLabels } from '../lib/edgeLabelLayout.js';

  let canvas;
  let container;
  let graph = null;
  let memberEdgeLabel = '';

  function stripNameMarks(name) {
    return (name.startsWith('「') && name.endsWith('」')) ? name.slice(1, -1) : name;
  }

  class ForceGraph {
    constructor(canvas, data) {
      this.canvas = canvas;
      this.ctx = canvas.getContext('2d');
      this.nodes = [];
      this.edges = [];
      this.dragging = null;
      this.hovering = null;
      this.offsetX = 0;
      this.offsetY = 0;
      this.scale = 1;
      this.panX = 0;
      this.panY = 0;
      this.alpha = 1;
      this.needsFit = true;
      this.labelsDirty = true;
      this.labelPositions = new Map();
      this.cameraTransition = null;
      this.params = layoutParams(1);
      this.running = true;
      this.updateData(data);
      this.setupEvents();
      this.tick();
    }
    updateData(data) {
      const prev = new Map(this.nodes.map(n => [n.id, n]));
      const chars = data.characters || [];
      const wvs = data.worldview || [];
      const orgs = data.organizations || [];
      const total = chars.length + wvs.length + orgs.length;
      this.params = layoutParams(total);
      const cx = this.canvas.width / 2;
      const cy = this.canvas.height / 2;
      const next = [];
      const place = (list, type, orbit, r) => {
        const n = list.length;
        list.forEach((item, i) => {
          const old = prev.get(item.id);
          if (old) {
            next.push({ id: item.id, label: stripNameMarks(item.name), type, x: old.x, y: old.y, vx: old.vx, vy: old.vy, r });
            return;
          }
          const a = n ? (i / n) * Math.PI * 2 : 0;
          next.push({
            id: item.id,
            label: stripNameMarks(item.name),
            type,
            x: cx + Math.cos(a) * orbit,
            y: cy + Math.sin(a) * orbit,
            vx: 0,
            vy: 0,
            r,
          });
        });
      };
      place(chars, 'character', this.params.charOrbit, 28);
      place(wvs, 'worldview', this.params.worldviewOrbit, 24);
      place(orgs, 'organization', this.params.orgOrbit, 26);

      const prevIds = [...prev.keys()].sort().join(',');
      const nextIds = next.map(n => n.id).sort().join(',');
      const structureChanged = prevIds !== nextIds;

      this.nodes = next;
      this.edges = [];
      (data.relations || []).forEach(r => {
        this.edges.push({ source: r.source_id, target: r.target_id, label: r.label });
      });
      orgs.forEach(o => {
        (o.members || []).forEach(mid => {
          this.edges.push({ source: o.id, target: mid, label: memberEdgeLabel });
        });
      });
      this.labelsDirty = true;

      if (structureChanged) {
        this.alpha = 1;
        this.needsFit = true;
      }
    }
    resize(w, h) {
      this.canvas.width = w;
      this.canvas.height = h;
      // Viewport changed after a settled layout — re-fit so the graph still fills the area.
      if (this.alpha < 0.005 && this.nodes.length) {
        this.needsFit = true;
      }
    }
    destroy() { this.running = false; }
    toWorld(mx, my) { return { x: (mx - this.panX) / this.scale, y: (my - this.panY) / this.scale }; }
    wake(minAlpha = 0.35) {
      this.alpha = Math.max(this.alpha, minAlpha);
    }
    fitView() {
      const target = fitTransform(this.nodes, this.canvas.width, this.canvas.height);
      if (matchMedia('(prefers-reduced-motion: reduce)').matches) { Object.assign(this, target); return; }
      this.cameraTransition = {
        from: { scale: this.scale, panX: this.panX, panY: this.panY },
        to: target,
        start: performance.now(),
      };
    }
    animateCamera(now) {
      if (!this.cameraTransition) return;
      const progress = (now - this.cameraTransition.start) / 320;
      Object.assign(this, cameraFrame(this.cameraTransition.from, this.cameraTransition.to, progress));
      if (progress >= 1) this.cameraTransition = null;
    }
    setupEvents() {
      const c = this.canvas;
      c.addEventListener('mousedown', e => {
        this.cameraTransition = null;
        const r = c.getBoundingClientRect();
        const p = this.toWorld(e.clientX - r.left, e.clientY - r.top);
        for (let i = this.nodes.length - 1; i >= 0; i--) {
          const n = this.nodes[i];
          if (Math.hypot(n.x - p.x, n.y - p.y) < n.r + 4) {
            this.dragging = n;
            this.offsetX = n.x - p.x;
            this.offsetY = n.y - p.y;
            this.wake(0.4);
            break;
          }
        }
      });
      c.addEventListener('mousemove', e => {
        const r = c.getBoundingClientRect();
        const p = this.toWorld(e.clientX - r.left, e.clientY - r.top);
        if (this.dragging) {
          this.dragging.x = p.x + this.offsetX;
          this.dragging.y = p.y + this.offsetY;
          this.dragging.vx = 0;
          this.dragging.vy = 0;
          this.wake(0.25);
          this.labelsDirty = true;
        }
        const previousHovering = this.hovering;
        this.hovering = null;
        for (let i = this.nodes.length - 1; i >= 0; i--) {
          if (Math.hypot(this.nodes[i].x - p.x, this.nodes[i].y - p.y) < this.nodes[i].r + 4) {
            this.hovering = this.nodes[i];
            break;
          }
        }
        if (previousHovering !== this.hovering) this.labelsDirty = true;
        c.style.cursor = this.hovering ? 'pointer' : 'default';
      });
      c.addEventListener('mouseup', () => { this.dragging = null; });
      c.addEventListener('mouseleave', () => { this.dragging = null; this.hovering = null; this.labelsDirty = true; });
      c.addEventListener('wheel', e => {
        e.preventDefault();
        const r = c.getBoundingClientRect();
        const mx = e.clientX - r.left, my = e.clientY - r.top;
        const factor = e.deltaY < 0 ? 1.1 : 1 / 1.1;
        const next = Math.max(0.15, Math.min(3, this.scale * factor));
        this.panX = mx - (mx - this.panX) * (next / this.scale);
        this.panY = my - (my - this.panY) * (next / this.scale);
        this.scale = next;
        this.needsFit = false; // user took over the camera
        this.cameraTransition = null;
      }, { passive: false });
    }
    tick(now = performance.now()) {
      if (!this.running) return;
      this.simulate();
      this.animateCamera(now);
      if (this.labelsDirty) this.layoutEdgeLabels();
      this.draw();
      requestAnimationFrame(() => this.tick());
    }
    simulate() {
      if (this.alpha < 0.005) {
        if (this.needsFit) {
          this.fitView();
          this.needsFit = false;
        }
        return;
      }
      this.labelsDirty = true;
      const nodes = this.nodes;
      const { restLength, repulsion, centerPull } = this.params;
      const k = 0.01;
      const damp = 0.85;
      const a = this.alpha;
      const center = { x: this.canvas.width / 2, y: this.canvas.height / 2 };
      const byId = new Map(nodes.map(n => [n.id, n]));

      for (let i = 0; i < nodes.length; i++) {
        if (nodes[i] === this.dragging) continue;
        let fx = (center.x - nodes[i].x) * centerPull * a;
        let fy = (center.y - nodes[i].y) * centerPull * a;
        for (let j = 0; j < nodes.length; j++) {
          if (i === j) continue;
          const dx = nodes[i].x - nodes[j].x;
          const dy = nodes[i].y - nodes[j].y;
          const dist = Math.max(Math.hypot(dx, dy), 1);
          const force = (repulsion / (dist * dist)) * a;
          fx += (dx / dist) * force;
          fy += (dy / dist) * force;
        }
        nodes[i].vx = (nodes[i].vx + fx) * damp;
        nodes[i].vy = (nodes[i].vy + fy) * damp;
        nodes[i].x += nodes[i].vx;
        nodes[i].y += nodes[i].vy;
      }
      for (const e of this.edges) {
        const s = byId.get(e.source);
        const t = byId.get(e.target);
        if (!s || !t) continue;
        const dx = t.x - s.x, dy = t.y - s.y, dist = Math.max(Math.hypot(dx, dy), 1);
        const force = (dist - restLength) * k * a;
        const fx = (dx / dist) * force, fy = (dy / dist) * force;
        if (s !== this.dragging) { s.vx += fx; s.vy += fy; }
        if (t !== this.dragging) { t.vx -= fx; t.vy -= fy; }
      }

      this.alpha *= 0.985;
      // Settle early when motion is already tiny (avoids long micro-jitter before fit).
      if (kineticEnergy(nodes) < 0.05 * Math.max(nodes.length, 1) && this.alpha < 0.15) {
        this.alpha = 0;
      }
    }
    layoutEdgeLabels() {
      const byId = new Map(this.nodes.map(n => [n.id, n]));
      const ctx = this.ctx;
      ctx.save();
      ctx.font = 'bold 13px sans-serif';
      const labels = this.edges.flatMap(edge => {
        const source = byId.get(edge.source), target = byId.get(edge.target);
        if (!edge.label || !source || !target) return [];
        return [{
          edge,
          x: (source.x + target.x) / 2,
          y: (source.y + target.y) / 2 - 5,
          dx: target.x - source.x,
          dy: target.y - source.y,
          width: ctx.measureText(edge.label).width,
          connected: this.hovering && (edge.source === this.hovering.id || edge.target === this.hovering.id),
        }];
      }).sort((a, b) => Number(b.connected) - Number(a.connected));
      this.labelPositions = new Map(arrangeEdgeLabels(labels).map(label => [label.edge, label]));
      ctx.restore();
      this.labelsDirty = false;
    }
    nodePath(ctx, n, pad = 0) {
      ctx.beginPath();
      if (n.type === 'organization') {
        const s = (n.r + pad) * 0.7;
        ctx.save(); ctx.translate(n.x, n.y); ctx.rotate(Math.PI / 4);
        ctx.rect(-s, -s, s * 2, s * 2); ctx.restore();
      } else if (n.type === 'worldview') {
        const s = (n.r + pad) * 0.9;
        ctx.moveTo(n.x, n.y - s); ctx.lineTo(n.x + s, n.y + s * 0.6); ctx.lineTo(n.x - s, n.y + s * 0.6);
        ctx.closePath();
      } else {
        ctx.arc(n.x, n.y, n.r + pad, 0, Math.PI * 2);
      }
    }
    draw() {
      const ctx = this.ctx, w = this.canvas.width, h = this.canvas.height;
      ctx.clearRect(0, 0, w, h);
      ctx.save();
      ctx.translate(this.panX, this.panY);
      ctx.scale(this.scale, this.scale);
      const hov = this.hovering;
      let neighborIds = null;
      if (hov) {
        neighborIds = new Set();
        for (const e of this.edges) {
          if (e.source === hov.id) neighborIds.add(e.target);
          else if (e.target === hov.id) neighborIds.add(e.source);
        }
      }
      const byId = new Map(this.nodes.map(n => [n.id, n]));
      for (const e of this.edges) {
        const s = byId.get(e.source), t = byId.get(e.target);
        if (!s || !t) continue;
        const connected = hov && (e.source === hov.id || e.target === hov.id);
        ctx.globalAlpha = hov && !connected ? 0.12 : 1;
        ctx.strokeStyle = connected ? '#7e9bff' : '#4d5577';
        ctx.lineWidth = connected ? 2.5 : 1.5;
        ctx.beginPath(); ctx.moveTo(s.x, s.y); ctx.lineTo(t.x, t.y); ctx.stroke();
        if (e.label) {
          const position = this.labelPositions.get(e);
          if (!position?.visible) continue;
          ctx.globalAlpha = connected ? 1 : (hov ? 0.1 : 0.3);
          ctx.font = connected ? 'bold 13px sans-serif' : '12px sans-serif';
          ctx.textAlign = 'center';
          ctx.textBaseline = 'middle';
          if (connected) {
            ctx.fillStyle = 'rgba(24, 29, 48, 0.94)';
            ctx.fillRect(position.x - position.width / 2, position.y - position.height / 2, position.width, position.height);
            ctx.fillStyle = '#e2e8ff';
          } else {
            ctx.fillStyle = '#b2bad0';
          }
          ctx.fillText(e.label, position.x, position.y);
        }
      }
      ctx.globalAlpha = 1;
      const colors = { character: '#5b8af5', worldview: '#4caf50', organization: '#ff9800' };
      for (const n of this.nodes) {
        const isHov = n === hov;
        const isNeighbor = neighborIds ? neighborIds.has(n.id) : false;
        ctx.globalAlpha = hov && !isHov && !isNeighbor ? 0.25 : 1;
        ctx.fillStyle = colors[n.type] || '#5b8af5';
        this.nodePath(ctx, n);
        ctx.fill();
        if (isHov || isNeighbor) {
          ctx.strokeStyle = isHov ? '#ffffff' : 'rgba(255,255,255,0.55)';
          ctx.lineWidth = isHov ? 3 : 2;
          this.nodePath(ctx, n, 3);
          ctx.stroke();
        }
        ctx.fillStyle = '#fff'; ctx.font = 'bold 13px sans-serif'; ctx.textAlign = 'center'; ctx.textBaseline = 'middle';
        const lbl = n.label.length > 6 ? n.label.slice(0, 5) + '…' : n.label;
        ctx.fillText(lbl, n.x, n.y);
      }
      ctx.globalAlpha = 1;
      if (hov) {
        ctx.fillStyle = 'rgba(0,0,0,0.8)'; ctx.font = '13px sans-serif';
        const tw = ctx.measureText(hov.label).width;
        ctx.fillRect(hov.x - tw / 2 - 7, hov.y - hov.r - 28, tw + 14, 22);
        ctx.fillStyle = '#fff'; ctx.textAlign = 'center'; ctx.textBaseline = 'middle';
        ctx.fillText(hov.label, hov.x, hov.y - hov.r - 17);
      }
      ctx.restore();
    }
  }

  onMount(async () => {
    memberEdgeLabel = $t('relations.edge.member');
    try { settings.set(await api('GET', '/api/settings')); } catch (e) {}
    initGraph();
    window.addEventListener('resize', handleResize);
  });

  // Refresh graph when UI locale changes so the embedded "member of" edge label tracks language.
  $: if ($uiLocale) {
    const next = $t('relations.edge.member');
    if (next !== memberEdgeLabel) {
      memberEdgeLabel = next;
      if (graph && $settings) graph.updateData($settings);
    }
  }

  onDestroy(() => {
    if (graph) graph.destroy();
    window.removeEventListener('resize', handleResize);
  });

  function handleResize() {
    if (graph && container && canvas) {
      canvas.width = container.clientWidth;
      canvas.height = container.clientHeight;
      graph.resize(canvas.width, canvas.height);
    }
  }

  function initGraph() {
    if (!canvas || !container || !$settings) return;
    canvas.width = container.clientWidth;
    canvas.height = container.clientHeight;
    if (graph) {
      graph.resize(canvas.width, canvas.height);
      graph.updateData($settings);
    } else {
      graph = new ForceGraph(canvas, $settings);
    }
  }

  $: if ($settings && graph) {
    graph.updateData($settings);
  }
</script>

<div bind:this={container} class="relative w-full bg-base-200 border border-base-content/10 rounded-lg overflow-hidden" style="height:calc(100vh - 180px)">
  <canvas bind:this={canvas}></canvas>
  <div class="absolute bottom-3 right-3 bg-base-300 border border-base-content/10 rounded-lg p-2 text-xs flex gap-4">
    <span><span class="inline-block w-2.5 h-2.5 rounded-full bg-[#5b8af5] mr-1 align-middle"></span>{$t('relations.legend.character')}</span>
    <span><span class="inline-block w-2.5 h-2.5 rounded-full bg-[#4caf50] mr-1 align-middle"></span>{$t('relations.legend.worldview')}</span>
    <span><span class="inline-block w-2.5 h-2.5 rounded-full bg-[#ff9800] mr-1 align-middle"></span>{$t('relations.legend.organization')}</span>
  </div>
</div>
