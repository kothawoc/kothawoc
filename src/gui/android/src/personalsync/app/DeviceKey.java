package personalsync.app;

import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import android.util.Log;

import java.io.File;
import java.io.FileOutputStream;
import java.nio.file.Files;
import java.security.KeyStore;
import java.security.SecureRandom;
import java.util.Arrays;

import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/** A random key for the core. Android's key store encrypts it, and does not let go of its own key. */
class DeviceKey {
    private static final String STORE = "AndroidKeyStore", ALIAS = "personalsync";
    private static final int NONCE = 12;

    /** Returns it in base64, or null if the key store does not work. */
    static String get(File file) {
        try {
            KeyStore ks = KeyStore.getInstance(STORE);
            ks.load(null);
            SecretKey k = (SecretKey) ks.getKey(ALIAS, null);
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            if (file.exists()) {
                if (k == null)
                    throw new IllegalStateException("the key store has lost the key");
                byte[] b = Files.readAllBytes(file.toPath());
                c.init(Cipher.DECRYPT_MODE, k, new GCMParameterSpec(128, b, 0, NONCE));
                return Base64.encodeToString(c.doFinal(b, NONCE, b.length - NONCE), Base64.NO_WRAP);
            }
            if (k == null) {
                KeyGenerator g = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, STORE);
                g.init(new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                        .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                        .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                        .setKeySize(256)
                        .build());
                k = g.generateKey();
            }
            byte[] secret = new byte[32];
            new SecureRandom().nextBytes(secret);
            c.init(Cipher.ENCRYPT_MODE, k);
            byte[] nonce = c.getIV(), sealed = c.doFinal(secret);
            byte[] all = Arrays.copyOf(nonce, NONCE + sealed.length);
            System.arraycopy(sealed, 0, all, NONCE, sealed.length);
            File tmp = new File(file.getPath() + ".new");
            try (FileOutputStream o = new FileOutputStream(tmp)) {
                o.write(all);
                o.getFD().sync();
            }
            if (!tmp.renameTo(file))
                throw new IllegalStateException("cannot store the key");
            return Base64.encodeToString(secret, Base64.NO_WRAP);
        } catch (Exception e) {
            Log.e("personalsync", "key store", e);
            return null; // put() leaves it out; the core says so if it needs it
        }
    }
}
