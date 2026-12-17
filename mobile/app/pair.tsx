import { Redirect, useLocalSearchParams } from "expo-router";

/** Deep-link target for flexibuckets://pair?server=…&code=…; forwards to the connect form. */
export default function Pair() {
  const { server, code } = useLocalSearchParams<{ server?: string; code?: string }>();
  if (!server || !code) return <Redirect href="/connect" />;
  return <Redirect href={{ pathname: "/connect", params: { server, code } }} />;
}
