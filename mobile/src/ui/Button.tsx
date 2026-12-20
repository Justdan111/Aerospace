import { Pressable, StyleSheet, Text } from 'react-native';

type Props = { title: string; onPress: () => void; quiet?: boolean };

export function Button({ title, onPress, quiet = false }: Props) {
  return (
    <Pressable
      accessibilityRole="button"
      onPress={onPress}
      style={({ pressed }) => [styles.button, quiet && styles.quiet, pressed && styles.pressed]}>
      <Text style={[styles.text, quiet && styles.quietText]}>{title}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  button: {
    minHeight: 44,
    paddingHorizontal: 16,
    borderRadius: 10,
    backgroundColor: '#111827',
    alignItems: 'center',
    justifyContent: 'center',
  },
  quiet: { backgroundColor: '#e5e7eb' },
  pressed: { opacity: 0.6 },
  text: { color: '#fff', fontSize: 16, fontWeight: '600' },
  quietText: { color: '#111827' },
});
