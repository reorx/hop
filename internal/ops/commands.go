package ops

import (
	"fmt"
	"regexp"
	"strings"
)

// ScriptCommand is what to run on a machine to use the install script: arg is an
// invite code, --check or --uninstall.
func (o *Ops) ScriptCommand(arg string) string {
	return "curl -fsSL " + o.publicURL + "/install.sh | bash -s -- " + arg
}

// InstallKeysCommand is what people run on their own computer to install the keys
// of everybody on machines. It can be repeated. The keys are fetched before the
// loop: in a pipe, a failure to fetch them would look like success. Like sync_keys
// in install.sh, it compares the key and not the line, which an administrator may
// have restricted with options in front.
func InstallKeysCommand(machines []Machine) string {
	return fmt.Sprintf(`pub=$(ssh hop keys) && for m in %s; do
  echo "$pub" | ssh $m 'while read -r t k n; do grep -qs "^[[:blank:]]*[^#[:blank:]].*$k" ~/.ssh/authorized_keys || printf "\n%%s\n" "$t $k $n" >> ~/.ssh/authorized_keys; done' && echo "$m 已装好" || echo "$m 没装上"
done`, targets(machines))
}

// RemoveKeysCommand is what people run on their own computer to take the keys of
// a person off machines. The name is the pattern of sed, which would otherwise
// take the dots in it for any character.
func RemoveKeysCommand(person string, machines []Machine) string {
	return fmt.Sprintf(`for m in %s; do
  ssh -n $m 'sed -i.hop "/ %s%s\$/d" ~/.ssh/authorized_keys && rm ~/.ssh/authorized_keys.hop' && echo "$m 已删除" || echo "$m 没删掉"
done`, targets(machines), keyComment, regexp.QuoteMeta(person))
}

func targets(machines []Machine) string {
	out := make([]string, len(machines))
	for i, m := range machines {
		out[i] = m.Target()
	}
	return strings.Join(out, " ")
}
