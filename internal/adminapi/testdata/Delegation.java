// Independent JDK signature check only, not an authorization decision.
import java.io.*;
import java.math.BigInteger;
import java.nio.charset.StandardCharsets;
import java.security.*;
import java.security.spec.RSAPublicKeySpec;
import java.util.Base64;

class Delegation {
    public static void main(String[] args) throws Exception {
        var input = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.US_ASCII));
        String[] jwt = input.readLine().split("\\.");
        String kid = input.readLine();
        var decoder = Base64.getUrlDecoder();
        var modulus = new BigInteger(1, decoder.decode(input.readLine()));
        var exponent = new BigInteger(1, decoder.decode(input.readLine()));
        var key = KeyFactory.getInstance("RSA").generatePublic(new RSAPublicKeySpec(modulus, exponent));
        var signature = Signature.getInstance("SHA256withRSA");
        signature.initVerify(key);
        signature.update((jwt[0] + "." + jwt[1]).getBytes(StandardCharsets.US_ASCII));
        if (!kid.equals("initial") || !signature.verify(decoder.decode(jwt[2]))) throw new Exception("verification failed");
        System.out.println("RS256_OK");
    }
}
