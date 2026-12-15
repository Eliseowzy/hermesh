# The JNI shim calls these by name.
-keep class io.hermesh.android.CoreJNI { native <methods>; }
-keep class io.hermesh.android.her.OfficeDevice { native <methods>; }
-keep class io.hermesh.android.CoreError { <init>(byte[], byte[]); }
# AndroidMath's FreeType JNI (libmain.so) finds these classes, their constructors and fields by name: without them
# the first formula drawn aborts the process ("JNI DETECTED ERROR ... mid == null").
-keep class com.pvporbit.freetype.** { *; }
# ML Kit's component registrars are made by reflection through their no-argument constructors. The library's own rule
# keeps only the classes, and R8 drops the constructors: the scanner's first BarcodeScanning.getClient() throws.
-keep class * implements com.google.firebase.components.ComponentRegistrar { <init>(); }
# protobuf-javalite reads the generated messages' fields by reflection.
-keep class * extends com.google.protobuf.GeneratedMessageLite { <fields>; }
