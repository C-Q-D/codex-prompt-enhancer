import type { ProgressFrame } from "./model";

// Velvet Pulse uses the prototype’s recording, mixer, rings, wave, export and star icons.
export const colors = ["#ff7384", "#ffb769", "#ee76ae", "#c7b5ff", "#ffe04d", "#87efb5"];
// 每 5 帧测一次指示灯面积，时间单位为秒
// prettier-ignore
const area=[
  [79,96,120,154,194,225,258,258,258,258,258,253,226,193,162,138,117,111,100,99,102,110,108,109,110,101,89,83,74,74],
  [69,78,99,119,144,164,190,203,219,225,235,235,235,226,219,209,196,193,176,165,146,129,110,105,87,84,73,69,68,69],
  [93,100,108,111,125,132,144,154,172,184,193,215,225,243,258,257,255,238,223,192,165,134,112,83,69,65,66,67,71,81],
  [110,86,75,70,63,64,73,79,92,99,109,126,139,150,167,179,193,204,211,224,235,241,242,240,230,217,197,173,148,128],
  [99,81,72,70,73,82,93,99,107,109,109,109,109,114,122,134,146,165,194,214,239,255,255,255,255,249,224,194,156,126],
  [144,128,113,105,99,99,104,106,106,103,93,86,81,72,67,72,87,108,134,172,201,239,251,252,252,252,252,222,190,168]
]
const tau = 2 * Math.PI,
  white = "#fbfafc";
export function createPainter(canvas: HTMLCanvasElement, i: number) {
  const c = canvas.getContext("2d")!;
  function dot(x: number, y: number, r: number, color: string, line = 0) {
    c.beginPath();
    c.arc(x, y, r, 0, tau);
    if (line) {
      c.strokeStyle = color;
      c.lineWidth = line;
      c.stroke();
    } else {
      c.fillStyle = color;
      c.fill();
    }
  }
  function stroke(path: string, color: string, width: number) {
    c.strokeStyle = color;
    c.lineWidth = width;
    c.stroke(new Path2D(path));
  }
  function glow(x: number, y: number, r: number, color: string, alpha: number) {
    const g = c.createRadialGradient(x, y, 0, x, y, r);
    g.addColorStop(0, color);
    g.addColorStop(1, color + "00");
    c.save();
    c.globalAlpha = alpha;
    c.fillStyle = g;
    c.fillRect(x - r, y - r, 2 * r, 2 * r);
    c.restore();
  }
  function icon(t: number) {
    const ink = colors[i],
      phase = t * tau,
      pulse = (period: number) => 0.5 - 0.5 * Math.cos(phase / period);
    c.save();
    c.lineCap = "round";
    c.lineJoin = "round";
    switch (i) {
      case 0: {
        const p = pulse(1.25);
        c.globalAlpha = 0.23 + 0.33 * p;
        dot(0, 0, 24 + 7 * p, ink, 5);
        c.globalAlpha = 1;
        dot(0, 0, 13 + 4 * p, ink);
        break;
      }
      case 1:
        for (let k = 0; k < 3; k++) {
          const x = (k - 1) * 20;
          stroke("M" + x + " -26v52", "#ffffff29", 5.5);
          dot(x, 18 * Math.sin(phase * 0.6 + (k * tau) / 3), 8.3, k === 1 ? ink : white);
        }
        break;
      case 2:
        c.rotate(phase * 0.4);
        for (const k of [-1, 1, 0]) dot(k * 8, k ? 4.6 : -9.2, 18.2, k < 0 ? ink : k ? "#80d4f9" : white, 5);
        break;
      case 3: {
        c.setLineDash([2, 9]);
        stroke("M-30 0H30", ink, 3);
        c.setLineDash([]);
        const h = 12 + 10 * Math.sin(phase * 0.8);
        const wave = new Path2D();
        for (let x = -30; x <= 30; x++) wave.lineTo(x, h * Math.sin((x * tau) / 60));
        c.strokeStyle = white;
        c.lineWidth = 6;
        c.stroke(wave);
        break;
      }
      case 4:
        dot(0, 0, 28, "#ffffff22", 6);
        c.rotate(phase * 0.6 - Math.PI / 2);
        c.beginPath();
        c.arc(0, 0, 28, 0, (tau * 7) / 12);
        c.lineWidth = 6;
        c.strokeStyle = white;
        c.stroke();
        dot(-24.25, -14, 6.5, ink);
        break;
      case 5: {
        const p = pulse(2),
          q = pulse(1);
        dot(22, -22, 4 + 3 * q, ink);
        c.rotate(0.51 * Math.sin(phase / 2));
        c.scale(1 + 0.28 * p, 1 + 0.28 * p);
        c.fillStyle = white;
        c.fill(new Path2D("M0 -24Q1 -1 24 0Q1 1 0 24Q-1 1 -24 0Q-1 -1 0 -24"));
        break;
      }
    }
    c.restore();
  }
  return (group: ProgressFrame["groups"][number], elapsed: string, chosen: boolean, sec: number) => {
    const status = group.status;
    const current = status === "now",
      waiting = status === "wait",
      failed = status === "fail";
    c.clearRect(0, 0, 462, 340);
    const samples = area[i],
      f = (sec * 12) % 30,
      k = Math.floor(f);
    const radius = Math.sqrt((samples[k] + (samples[(k + 1) % 30] - samples[k]) * (f - k)) / Math.PI);
    const p = current ? Math.max(0, (radius - 4.4) / 4.8) : 0;
    const ink = failed ? "#ff7384" : colors[i];
    canvas.style.transform = "translateY(" + ((-8 * p) / 340) * 100 + "%) scale(" + (0.994 + 0.027 * p) + ")";
    c.save();
    c.beginPath();
    c.roundRect(0, 0, 462, 340, 54);
    const fill = c.createLinearGradient(0, 0, 0, 340);
    fill.addColorStop(0, "#1c191e");
    fill.addColorStop(1, "#131114");
    c.fillStyle = fill;
    c.fill();
    c.clip();
    glow(68, 44, 79, ink, waiting ? 0.04 : 0.093 + 0.074 * p);
    const rim = c.createLinearGradient(0, 0, 0, 340);
    rim.addColorStop(0, "#ffefe52b");
    rim.addColorStop(0.22, "#ffefe510");
    rim.addColorStop(0.98, "#ffefe513");
    rim.addColorStop(1, "#0009");
    c.strokeStyle = rim;
    c.lineWidth = 3;
    c.stroke();
    stroke("M53 1H409", "#fff4ed12", 2);
    if (chosen || failed) {
      c.strokeStyle = ink + "85";
      c.lineWidth = 5;
      c.stroke();
    }
    if (current) {
      glow(417, 51, 13 + 11 * p, ink, 0.09 + 0.13 * p);
      c.globalAlpha = 0.44 + 0.56 * p;
      dot(417, 51, radius, ink);
      c.globalAlpha = 1;
    } else if (status === "done") {
      c.lineCap = "round";
      c.lineJoin = "round";
      stroke("M400 51l10 10 20 -23", ink, 5);
    } else if (failed || status === "halt") {
      stroke("M405 39l24 24M405 63l24 -24", ink, 5);
    } else dot(417, 51, 7, "#ffffff35", 3);
    c.fillStyle = waiting ? "#cec8cd" : white;
    c.font = '600 47px "Microsoft YaHei UI",sans-serif';
    c.fillText(group.label, 44, 218, 380);
    c.textAlign = "left";
    c.font = '400 40px "CPE Progress Inter",Inter,"Segoe UI",sans-serif';
    c.fillStyle = current || failed ? ink : waiting ? "#8f8991" : "#b8b1b9";
    c.fillText(elapsed, 44, 291, 375);
    c.translate(87, 87);
    c.scale(1.18, 1.18);
    icon(current ? sec : 0);
    c.restore();
    if (waiting) {
      c.save();
      c.beginPath();
      c.roundRect(0, 0, 462, 340, 54);
      c.clip();
      c.fillStyle = "#0c0a0d50";
      c.fillRect(0, 0, 462, 340);
      c.restore();
    }
  };
}
