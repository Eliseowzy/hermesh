import java.awt.*; import java.awt.image.BufferedImage; import java.io.*; import java.nio.file.*; import java.util.*; import java.util.List; import javax.imageio.ImageIO;
// Compares two renderers' pictures of the same formulas: ink boxes after one common scale, and overlap of the ink.
public class Compare {
  static boolean[][] ink(BufferedImage im) { int w = im.getWidth(), h = im.getHeight(); boolean[][] m = new boolean[h][w];
    for (int y = 0; y < h; y++) for (int x = 0; x < w; x++) { int p = im.getRGB(x, y), a = p >>> 24, lum = (((p >> 16) & 255) * 3 + ((p >> 8) & 255) * 6 + (p & 255)) / 10; m[y][x] = a > 96 && lum < 128; } return m; }
  static int[] box(boolean[][] m) { int x0 = 1 << 30, y0 = 1 << 30, x1 = -1, y1 = -1; for (int y = 0; y < m.length; y++) for (int x = 0; x < m[0].length; x++) if (m[y][x]) { x0 = Math.min(x0, x); y0 = Math.min(y0, y); x1 = Math.max(x1, x); y1 = Math.max(y1, y); } return new int[] {x0, y0, x1 - x0 + 1, y1 - y0 + 1}; }
  static BufferedImage crop(BufferedImage im, int[] b, double scale) { int w = Math.max(1, (int) Math.round(b[2] * scale)), h = Math.max(1, (int) Math.round(b[3] * scale)); BufferedImage o = new BufferedImage(w, h, BufferedImage.TYPE_INT_ARGB); Graphics2D g = o.createGraphics();
    g.setColor(Color.WHITE); g.fillRect(0, 0, w, h); g.setRenderingHint(RenderingHints.KEY_INTERPOLATION, RenderingHints.VALUE_INTERPOLATION_BICUBIC); g.drawImage(im, 0, 0, w, h, b[0], b[1], b[0] + b[2], b[1] + b[3], null); g.dispose(); return o; }
  public static void main(String[] a) throws Exception {
    File da = new File(a[0]), db = new File(a[1]); String[] names = a[2].split(","); List<double[]> rows = new ArrayList<>(); List<BufferedImage[]> pics = new ArrayList<>();
    List<Double> ratios = new ArrayList<>(); Map<Integer, Object[]> loaded = new TreeMap<>();
    for (int i = 0; i < 200; i++) { File fa = new File(da, i + ".png"), fb = new File(db, i + ".png"); if (!fa.exists() || !fb.exists()) continue;
      BufferedImage ia = ImageIO.read(fa), ib = ImageIO.read(fb); int[] ba = box(ink(ia)), bb = box(ink(ib)); if (ba[2] <= 0 || bb[2] <= 0) continue; loaded.put(i, new Object[] {ia, ba, ib, bb}); ratios.add((double) ba[2] / bb[2]); }
    Collections.sort(ratios); double k = ratios.get(ratios.size() / 2); // one scale for all: the median width ratio
    StringBuilder out = new StringBuilder("i\twidth_ratio\theight_ratio\toverlap\n");
    for (Map.Entry<Integer, Object[]> e : loaded.entrySet()) { Object[] o = e.getValue(); BufferedImage A = crop((BufferedImage) o[0], (int[]) o[1], 1), B = crop((BufferedImage) o[2], (int[]) o[3], k);
      boolean[][] ma = ink(A), mb = ink(B); int w = Math.max(A.getWidth(), B.getWidth()), h = Math.max(A.getHeight(), B.getHeight()), inter = 0, uni = 0;
      int ax = (w - A.getWidth()) / 2, ay = (h - A.getHeight()) / 2, bx = (w - B.getWidth()) / 2, by = (h - B.getHeight()) / 2;
      for (int y = 0; y < h; y++) for (int x = 0; x < w; x++) { boolean pa = y - ay >= 0 && y - ay < ma.length && x - ax >= 0 && x - ax < ma[0].length && ma[y - ay][x - ax], pb = y - by >= 0 && y - by < mb.length && x - bx >= 0 && x - bx < mb[0].length && mb[y - by][x - bx]; if (pa && pb) inter++; if (pa || pb) uni++; }
      out.append(e.getKey()).append('\t').append(String.format("%.3f\t%.3f\t%.3f\n", (double) B.getWidth() / A.getWidth(), (double) B.getHeight() / A.getHeight(), uni == 0 ? 0 : (double) inter / uni)); pics.add(new BufferedImage[] {A, B}); rows.add(new double[] {e.getKey()}); }
    Files.write(Paths.get(a[3] + ".tsv"), out.toString().getBytes("UTF-8"));
    // A sheet to look at: each formula, first renderer on the left, second (scaled) on the right.
    int colW = 0, total = 0; for (BufferedImage[] p : pics) { colW = Math.max(colW, Math.max(p[0].getWidth(), p[1].getWidth())); total += Math.max(p[0].getHeight(), p[1].getHeight()) + 24; }
    int perSheet = 22, sheet = 0; for (int s = 0; s < pics.size(); s += perSheet, sheet++) { int hh = 40; for (int i = s; i < Math.min(pics.size(), s + perSheet); i++) hh += Math.max(pics.get(i)[0].getHeight(), pics.get(i)[1].getHeight()) + 24;
      BufferedImage S = new BufferedImage(colW * 2 + 160, hh, BufferedImage.TYPE_INT_RGB); Graphics2D g = S.createGraphics(); g.setColor(Color.WHITE); g.fillRect(0, 0, S.getWidth(), hh); g.setColor(Color.GRAY); g.setFont(new Font("SansSerif", Font.PLAIN, 20)); g.drawString(names[0], 70, 26); g.drawString(names[1] + " (x" + String.format("%.2f", k) + ")", colW + 110, 26); int y = 40;
      for (int i = s; i < Math.min(pics.size(), s + perSheet); i++) { BufferedImage[] p = pics.get(i); g.setColor(Color.GRAY); g.drawString("#" + (int) rows.get(i)[0], 6, y + 24); g.drawImage(p[0], 70, y, null); g.drawImage(p[1], colW + 110, y, null); y += Math.max(p[0].getHeight(), p[1].getHeight()) + 24; }
      g.dispose(); ImageIO.write(S, "png", new File(a[3] + "-" + sheet + ".png")); }
    System.out.println("pairs " + pics.size() + " scale " + k);
  }
}
