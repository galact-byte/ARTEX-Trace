import java.nio.file.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.prefs.*;

// Existing settings are read by the host with read-only registry access. This
// factory never constructs WindowsPreferences, whose constructors can write.
public final class ReadOnlyPreferencesFactory implements PreferencesFactory {
 private final Preferences user=new Memory(null,"");
 private final Preferences system=new Memory(null,"");
 public ReadOnlyPreferencesFactory(){
  try{
   for(String line:Files.readAllLines(Path.of(System.getProperty("artex.capture.preferences")))){
    String[] fields=line.split("\\t",-1);if(fields.length!=3)throw new IllegalArgumentException("Invalid preference snapshot");
    String path=unbase(fields[0]);Preferences node=user;
    if(!path.isEmpty())for(String part:path.split("\\\\"))node=node.node(decode(part,false));
    node.put(decode(unbase(fields[1]),false),decode(unbase(fields[2]),true));
   }
  }catch(Exception e){throw new IllegalStateException("Existing preference snapshot unavailable",e);}
 }
 private static String unbase(String value){return new String(Base64.getDecoder().decode(value),StandardCharsets.UTF_8);}
 static String decode(String value,boolean isValue){
  if(value.startsWith("/!"))throw new IllegalArgumentException("Unsupported alternate preference name encoding");
  StringBuilder out=new StringBuilder();
  for(int i=0;i<value.length();i++){
   char ch=value.charAt(i);
   if(ch=='/'&&i+1<value.length()){
    char next=value.charAt(i+1);
    if(isValue&&next=='u'){
     if(i+6>value.length())throw new IllegalArgumentException("Invalid preference value encoding");
     ch=(char)Integer.parseInt(value.substring(i+2,i+6),16);i+=5;
    }else if(next>='A'&&next<='Z'){ch=next;i++;}
    else if(next=='/'){ch='\\';i++;}
   }else if(ch=='\\')ch='/';
   out.append(ch);
  }return out.toString();
 }
 public Preferences userRoot(){return user;}
 public Preferences systemRoot(){return system;}
 private static final class Memory extends AbstractPreferences {
  private final Map<String,String> values=new HashMap<>();
  Memory(AbstractPreferences parent,String name){super(parent,name);}
  protected void putSpi(String key,String value){values.put(key,value);}
  protected String getSpi(String key){return values.get(key);}
  protected void removeSpi(String key){values.remove(key);}
  protected void removeNodeSpi(){values.clear();}
  protected String[] keysSpi(){return values.keySet().toArray(String[]::new);}
  protected String[] childrenNamesSpi(){return new String[0];}
  protected AbstractPreferences childSpi(String name){return new Memory(this,name);}
  protected void syncSpi(){}
  protected void flushSpi(){}
 }
}
