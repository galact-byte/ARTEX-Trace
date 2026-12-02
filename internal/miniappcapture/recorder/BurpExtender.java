import burp.*;
import java.nio.file.*;

public final class BurpExtender implements IBurpExtender,IHttpListener {
 private IBurpExtenderCallbacks api;
 private Path out;
 public void registerExtenderCallbacks(IBurpExtenderCallbacks callbacks){
  api=callbacks;
  try {
   Path dir=Path.of(System.getProperty("artex.capture.dir"));
   if(!Files.isDirectory(dir))throw new IllegalStateException("Evidence directory missing");
   int port=Integer.parseInt(System.getProperty("artex.capture.port"));
   api.setExtensionName("Task-scoped passive recorder");
   api.setProxyInterceptionEnabled(false);
   api.loadConfigFromJson("{\"proxy\":{\"request_listeners\":[{\"listen_mode\":\"loopback_only\",\"listener_port\":"+port+",\"running\":true,\"certificate_mode\":\"per_host\"}]}}");
   String listener=api.saveConfigAsJson("proxy.request_listeners");
   Files.writeString(dir.resolve("listener-config.json"),listener);
   out=dir.resolve("http.ndjson");Files.createFile(out);
   api.registerHttpListener(this);
   Files.writeString(dir.resolve("extension-ready.txt"),"Passive exact-domain TLS443 recorder; no window input.\n");
  }catch(Exception e){api.printError("Scoped recorder unavailable: "+e);}
 }
 public void processHttpMessage(int tool,boolean request,IHttpRequestResponse message){
  if(tool!=IBurpExtenderCallbacks.TOOL_PROXY||out==null)return;
  IHttpService service=message.getHttpService();if(service==null)return;
  try{ScopedEvidence.write(out,service.getHost(),service.getPort(),"https".equalsIgnoreCase(service.getProtocol()),message.getRequest(),request?null:message.getResponse());}
  catch(Exception e){try{Files.writeString(out.resolveSibling("capture-error.txt"),"Capture write failed; evidence incomplete.\n");}catch(Exception ignored){}}
 }
}
