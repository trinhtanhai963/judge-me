package handlers

import (
	"strings"

	"github.com/gofiber/fiber/v2"
)

func GetTemplate(c *fiber.Ctx) error {
	lang := strings.ToUpper(c.Params("lang"))

	var template string
	switch lang {
	case "CPP", "CPP03", "CPP11", "CPP14", "CPP17", "CPP20", "C", "C11":
		template = `#include <iostream>

using namespace std;

int main() {
    ios_base::sync_with_stdio(0);
    cin.tie(NULL);

    // Your code here

    return 0;
}
`
	case "JAVA", "JAVA8", "JAVA9", "JAVA10", "JAVA11":
		template = `import java.util.Scanner;

public class Main {
    public static void main(String[] args) {
        Scanner sc = new Scanner(System.in);
        // Your code here
    }
}
`
	case "PYTHON", "PY", "PY2", "PY3":
		template = `import sys

def main():
    # Your code here
    pass

if __name__ == '__main__':
    main()
`
	case "PAS", "PASCAL":
		template = `program Main;
begin
    { Your code here }
end.
`
	default:
		template = "// Write your code here"
	}

	return c.JSON(fiber.Map{
		"language": lang,
		"template": template,
	})
}
