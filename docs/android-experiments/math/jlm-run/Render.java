import java.awt.*; import java.awt.image.BufferedImage; import java.io.*; import java.nio.file.*; import java.util.*;
import org.scilab.forge.jlatexmath.*;
public class Render {
  public static void main(String[] a) throws Exception {
    StringBuilder out = new StringBuilder("[");
    for (String line : Files.readAllLines(Paths.get(a[0]))) {
      String[] p = line.split("\t"); String tex = new String(Base64.getDecoder().decode(p[2]), "UTF-8"); boolean display = p[1].equals("1");
      String err = null; int w = 0, h = 0;
      try {
        TeXIcon icon = new TeXFormula(tex).createTeXIcon(display ? TeXConstants.STYLE_DISPLAY : TeXConstants.STYLE_TEXT, 54f);
        w = icon.getIconWidth(); h = icon.getIconHeight();
        BufferedImage img = new BufferedImage(Math.max(1, w), Math.max(1, h), BufferedImage.TYPE_INT_ARGB); Graphics2D g = img.createGraphics();
        g.setColor(Color.WHITE); g.fillRect(0, 0, w, h); icon.setForeground(Color.BLACK); icon.paintIcon(null, g, 0, 0); g.dispose();
        javax.imageio.ImageIO.write(img, "png", new File(a[1], p[0] + ".png"));
      } catch (Throwable e) { err = e.getClass().getSimpleName() + ": " + String.valueOf(e.getMessage()).replace("\n", " "); }
      out.append(out.length() > 1 ? "," : "").append("{\"i\":").append(p[0]).append(",\"ok\":").append(err == null).append(",\"w\":").append(w).append(",\"h\":").append(h)
         .append(",\"err\":\"").append(err == null ? "" : err.replace("\\", "\\\\").replace("\"", "'")).append("\"}");
    }
    Files.write(Paths.get(a[1], "result.json"), out.append("]").toString().getBytes("UTF-8"));
  }
}
