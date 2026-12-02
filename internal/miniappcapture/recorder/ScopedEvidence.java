import java.io.IOException;
import java.nio.file.*;
import java.util.*;

public final class ScopedEvidence {
 private static final Set<String> domains=new HashSet<>(Arrays.asList(System.getProperty("artex.capture.domains","").split(",")));
 public static synchronized boolean write(Path out,String host,int port,boolean tls,byte[] request,byte[] response)throws IOException {
  if(host==null || port!=443 || !tls || !domains.contains(host.toLowerCase(Locale.ROOT)))return false;
  host=host.toLowerCase(Locale.ROOT);
  if(!host.matches("[a-z0-9.-]+"))return false;
  if((request!=null && request.length>2*1024*1024)||(response!=null && response.length>2*1024*1024)||(Files.exists(out)&&Files.size(out)>32*1024*1024)){
   Files.writeString(out.resolveSibling("capture-truncated.txt"),"Capture size limit reached; coverage is incomplete.");return false;
  }
  Base64.Encoder b64=Base64.getEncoder();
  String req=request==null?"null":"\""+b64.encodeToString(request)+"\"";
  String res=response==null?"null":"\""+b64.encodeToString(response)+"\"";
  Files.writeString(out,"{\"time_ms\":"+System.currentTimeMillis()+",\"host\":\""+host+"\",\"port\":443,\"tls\":true,\"request\":"+req+",\"response\":"+res+"}\n",StandardOpenOption.CREATE,StandardOpenOption.APPEND);
  return true;
 }
}
