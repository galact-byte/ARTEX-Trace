import java.nio.file.*;
import java.util.*;
public final class ScopedEvidenceTest {
 public static void main(String[] args) throws Exception {
  Path out=Path.of(args[0]); byte[] request="GET / HTTP/1.1\r\nHost: m.kuaidi100.com\r\n\r\n".getBytes();
  if(!ScopedEvidence.write(out,"m.kuaidi100.com",443,true,request,null))throw new AssertionError("authorized exact host missing");
  for(String host:List.of("kuaidi100.com","evil.m.kuaidi100.com","other.com","m.kuaidi100.com.evil"))
   if(ScopedEvidence.write(out,host,443,true,request,null))throw new AssertionError("out of scope: "+host);
  if(ScopedEvidence.write(out,"m.kuaidi100.com",80,false,request,null))throw new AssertionError("port expanded");
  if(Files.readAllLines(out).size()!=1)throw new AssertionError("out of scope evidence persisted");
  System.out.println("exact-host, TLS443 and unrelated-host rejection passed");
 }
}
